package kubernetes

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func noTokFunc() (string, error) {
	return "", errors.New("no token found")
}

func stringTok(tok string) func() (string, error) {
	return func() (string, error) {
		return tok, nil
	}
}

func failFunc(t *testing.T) func() (string, error) {
	return func() (string, error) {
		t.FailNow()
		return noTokFunc()
	}
}

func TestTokenCacheDataRace(t *testing.T) {
	t.Parallel()
	ch := make(chan struct{})

	for range 1000 {
		var tokenCache1, tokenCache2 *tokenCache

		mgr := NewTokenCacheManager()

		go func() {
			tokenCache1 = mgr.GetOrCreateTokenCache(1)
			ch <- struct{}{}
		}()

		go func() {
			tokenCache2 = mgr.GetOrCreateTokenCache(1)
			ch <- struct{}{}
		}()

		<-ch
		<-ch

		if tokenCache1 != tokenCache2 {
			t.FailNow()
		}
	}
}

func TestTokenCache(t *testing.T) {
	t.Parallel()
	mgr := NewTokenCacheManager()
	tc1 := mgr.GetOrCreateTokenCache(1)
	tc2 := mgr.GetOrCreateTokenCache(2)
	tc3 := mgr.GetOrCreateTokenCache(3)

	uid := portainer.UserID(2)
	tokenString1 := "token-string-1"
	tokenString2 := "token-string-2"

	tok, err := tc1.getOrAddToken(uid, stringTok(tokenString1))
	if err != nil || tok != tokenString1 {
		t.FailNow()
	}

	tok, err = tc1.getOrAddToken(uid, failFunc(t))
	if err != nil || tok != tokenString1 {
		t.FailNow()
	}

	tok, err = tc2.getOrAddToken(uid, stringTok(tokenString2))
	if err != nil || tok != tokenString2 {
		t.FailNow()
	}

	_, err = tc3.getOrAddToken(uid, noTokFunc)
	if err == nil {
		t.FailNow()
	}

	// Remove one user from all the caches

	mgr.RemoveUserFromCache(uid)

	_, err = tc1.getOrAddToken(uid, noTokFunc)
	if err == nil {
		t.FailNow()
	}

	_, err = tc2.getOrAddToken(uid, noTokFunc)
	if err == nil {
		t.FailNow()
	}

	_, err = tc3.getOrAddToken(uid, noTokFunc)
	if err == nil {
		t.FailNow()
	}
}

type tokenResult struct {
	token string
	err   error
}

// blockingTok returns a token func that signals on started and waits for release before returning tok
func blockingTok(tok string, started chan<- struct{}, release <-chan struct{}) func() (string, error) {
	return func() (string, error) {
		started <- struct{}{}
		<-release

		return tok, nil
	}
}

func TestTokenCacheSlowMissDoesNotBlockOtherUsers(t *testing.T) {
	t.Parallel()

	mgr := NewTokenCacheManager()
	tc := mgr.GetOrCreateTokenCache(1)

	slowUser := portainer.UserID(1)
	cachedUser := portainer.UserID(2)

	tok, err := tc.getOrAddToken(cachedUser, stringTok("cached"))
	require.NoError(t, err)
	require.Equal(t, "cached", tok)

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		tok, err := tc.getOrAddToken(slowUser, blockingTok("slow", started, release))
		assert.NoError(t, err)
		assert.Equal(t, "slow", tok)
	}()

	<-started

	// A hit for another user is served while the slow fetch is in flight
	tok, err = tc.getOrAddToken(cachedUser, failFunc(t))
	require.NoError(t, err)
	require.Equal(t, "cached", tok)

	// The invalidation hook returns while the slow fetch is in flight
	mgr.RemoveUserFromCache(cachedUser)

	close(release)
	<-done
}

func TestTokenCacheConcurrentMissesShareFetch(t *testing.T) {
	t.Parallel()

	mgr := NewTokenCacheManager()
	tc := mgr.GetOrCreateTokenCache(1)

	uid := portainer.UserID(1)

	var calls atomic.Int32
	release := make(chan struct{})
	fetch := func() (string, error) {
		calls.Add(1)
		<-release

		return "token", nil
	}

	const callers = 10

	results := make(chan tokenResult, callers)
	for range callers {
		go func() {
			tok, err := tc.getOrAddToken(uid, fetch)
			results <- tokenResult{token: tok, err: err}
		}()
	}

	// Callers that arrive after the fetch finishes hit the cache, so the count stays at one either way
	close(release)

	for range callers {
		result := <-results
		require.NoError(t, result.err)
		require.Equal(t, "token", result.token)
	}

	require.Equal(t, int32(1), calls.Load())
}

// The fetch sets up shared role bindings with read-modify-write updates, so fetches for different
// users must never overlap
func TestTokenCacheMissesForDifferentUsersDoNotOverlap(t *testing.T) {
	t.Parallel()

	mgr := NewTokenCacheManager()
	tc := mgr.GetOrCreateTokenCache(1)

	var active, maxActive atomic.Int32
	fetch := func() (string, error) {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}

		time.Sleep(time.Millisecond)
		active.Add(-1)

		return "token", nil
	}

	const users = 10

	results := make(chan tokenResult, users)
	for i := range users {
		go func() {
			tok, err := tc.getOrAddToken(portainer.UserID(i), fetch)
			results <- tokenResult{token: tok, err: err}
		}()
	}

	for range users {
		result := <-results
		require.NoError(t, result.err)
		require.Equal(t, "token", result.token)
	}

	require.Equal(t, int32(1), maxActive.Load())
}

func TestTokenCacheInvalidationDuringFetchSkipsCaching(t *testing.T) {
	t.Parallel()

	mgr := NewTokenCacheManager()
	tc := mgr.GetOrCreateTokenCache(1)

	uid := portainer.UserID(1)

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		tok, err := tc.getOrAddToken(uid, blockingTok("stale", started, release))
		assert.NoError(t, err)
		assert.Equal(t, "stale", tok)
	}()

	<-started

	mgr.RemoveUserFromCache(uid)

	// A fetch after the invalidation does not join the in-flight one from before it
	freshDone := make(chan struct{})

	go func() {
		defer close(freshDone)

		tok, err := tc.getOrAddToken(uid, stringTok("fresh"))
		assert.NoError(t, err)
		assert.Equal(t, "fresh", tok)
	}()

	close(release)
	<-done
	<-freshDone

	// The stale token was not cached, the fresh one was
	tok, err := tc.getOrAddToken(uid, failFunc(t))
	require.NoError(t, err)
	require.Equal(t, "fresh", tok)
}

func TestTokenCacheStopsWaitingForASlowFetch(t *testing.T) {
	t.Parallel()

	mgr := NewTokenCacheManager()
	tc := mgr.GetOrCreateTokenCache(1)
	tc.timeout = 10 * time.Millisecond

	uid := portainer.UserID(1)

	started := make(chan struct{}, 1)
	release := make(chan struct{})

	// The caller gives up while the fetch is still running
	_, err := tc.getOrAddToken(uid, blockingTok("slow", started, release))
	require.ErrorIs(t, err, errUserServiceAccountTokenRequestTimeout)

	// The fetch carries on, and the next caller either joins it or finds its token cached
	close(release)

	tc.timeout = userServiceAccountTokenRequestTimeout

	tok, err := tc.getOrAddToken(uid, failFunc(t))
	require.NoError(t, err)
	require.Equal(t, "slow", tok)
}
