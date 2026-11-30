package kubernetes

import (
	"errors"
	"strconv"
	"sync"
	"time"

	portainer "github.com/portainer/portainer/api"

	"golang.org/x/sync/singleflight"
)

const userServiceAccountTokenRequestTimeout = 30 * time.Second

var errUserServiceAccountTokenRequestTimeout = errors.New("timed out requesting the user's service account token")

// TokenCacheManager represents a service used to manage multiple tokenCache objects.
type TokenCacheManager struct {
	tokenCaches map[portainer.EndpointID]*tokenCache
	mu          sync.Mutex
}

type tokenCache struct {
	userTokenCache map[portainer.UserID]string
	mu             sync.Mutex
	fetchMu        sync.Mutex
	generation     uint64
	requests       singleflight.Group
	timeout        time.Duration
}

// NewTokenCacheManager returns a pointer to a new instance of TokenCacheManager
func NewTokenCacheManager() *TokenCacheManager {
	return &TokenCacheManager{
		tokenCaches: make(map[portainer.EndpointID]*tokenCache),
	}
}

// GetOrCreateTokenCache will get the tokenCache from the manager map of caches if it exists,
// otherwise it will create a new tokenCache object, associate it to the manager map of caches
// and return a pointer to that tokenCache instance.
func (manager *TokenCacheManager) GetOrCreateTokenCache(endpointID portainer.EndpointID) *tokenCache {
	manager.mu.Lock()
	defer manager.mu.Unlock()

	if tc, ok := manager.tokenCaches[endpointID]; ok {
		return tc
	}

	tc := &tokenCache{
		userTokenCache: make(map[portainer.UserID]string),
		timeout:        userServiceAccountTokenRequestTimeout,
	}

	manager.tokenCaches[endpointID] = tc

	return tc
}

// RemoveUserFromCache will ensure that the specific userID is removed from all registered caches.
func (manager *TokenCacheManager) RemoveUserFromCache(userID portainer.UserID) {
	manager.mu.Lock()
	for _, tc := range manager.tokenCaches {
		tc.removeToken(userID)
	}
	manager.mu.Unlock()
}

func (cache *tokenCache) getOrAddToken(userID portainer.UserID, tokenGetFunc func() (string, error)) (string, error) {
	token, generation, ok := cache.cachedToken(userID)
	if ok {
		return token, nil
	}

	key := strconv.Itoa(int(userID)) + "/" + strconv.FormatUint(generation, 10)
	request := cache.requests.DoChan(key, func() (any, error) {
		return cache.fetchToken(userID, generation, tokenGetFunc)
	})

	select {
	case result := <-request:
		if result.Err != nil {
			return "", result.Err
		}

		return result.Val.(string), nil
	case <-time.After(cache.timeout):
		return "", errUserServiceAccountTokenRequestTimeout
	}
}

func (cache *tokenCache) cachedToken(userID portainer.UserID) (string, uint64, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()

	token, ok := cache.userTokenCache[userID]

	return token, cache.generation, ok
}

func (cache *tokenCache) fetchToken(userID portainer.UserID, generation uint64, tokenGetFunc func() (string, error)) (string, error) {
	cache.fetchMu.Lock()
	defer cache.fetchMu.Unlock()

	if token, _, ok := cache.cachedToken(userID); ok {
		return token, nil
	}

	token, err := tokenGetFunc()
	if err != nil {
		return "", err
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()

	if cache.generation == generation {
		cache.userTokenCache[userID] = token
	}

	return token, nil
}

func (cache *tokenCache) removeToken(userID portainer.UserID) {
	cache.mu.Lock()
	cache.generation++
	delete(cache.userTokenCache, userID)
	cache.mu.Unlock()
}
