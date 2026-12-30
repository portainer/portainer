// Package stacksecret persists encrypted, versioned Portainer stack secrets.
package stacksecret

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"path"
	"strconv"
	"time"

	portainer "github.com/portainer/portainer/api"
	dserrors "github.com/portainer/portainer/api/dataservices/errors"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

const Bucket = "stack_secrets"
const MaxValue = 64 << 10

var (
	ErrConflict = errors.New("secret version conflict")
	ErrInvalid  = errors.New("invalid secret reference or value")
)

type Metadata struct {
	AccessControl *AccessControl `json:"accessControl,omitempty"`
	Reference     string         `json:"reference" validate:"required" example:"secret://local/apps/DB_PASSWORD"`
	Version       uint64         `json:"version" validate:"required" example:"1"`
	// Unix timestamp in seconds.
	UpdatedAt int64 `json:"updatedAt" validate:"required"`
}

// Record is the database and backup format only. Never return it from the API.
type Record struct {
	Metadata
	Ciphertexts [][]byte `json:"ciphertexts"`
}

type Store struct {
	db    portainer.Connection
	alias string
	aead  cipher.AEAD
}

func New(db portainer.Connection, alias string, key []byte) (*Store, error) {
	if db == nil || len(key) != 32 {
		return nil, errors.New("expected a valid provider name, database and a 32-byte encryption key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return (&Store{db: db, aead: aead}).Namespace(alias)
}

// Namespace shares the configured key but binds ciphertext to each full URI.
func (s *Store) Namespace(alias string) (*Store, error) {
	ref, err := spec.Parse("secret://" + alias + "/test")
	if err != nil || ref.Provider != alias {
		return nil, ErrInvalid
	}
	store := &Store{db: s.db, alias: alias, aead: s.aead}
	// Detect an accidental key change before creating mixed-key histories.
	err = store.each(func(r *Record) error {
		v, err := store.open(r, r.Version)
		clear(v)
		return err
	})
	if err != nil {
		return nil, errors.New("cannot open stored secrets. Check the provider encryption key")
	}
	return store, nil
}

// The provider catalog is outside the secret:// namespace. No grant or
// management request for a secret can read it. Keep only the current revision.
const catalogKey = "@providers"

func (s *Store) LoadCatalog() ([]byte, uint64, error) {
	var record Record
	err := s.db.GetObject(Bucket, []byte(catalogKey), &record)
	if errors.Is(err, dserrors.ErrObjectNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if record.Reference != catalogKey {
		return nil, 0, ErrInvalid
	}
	data, err := s.open(&record, record.Version)
	return data, record.Version, err
}

func (s *Store) SaveCatalog(data []byte, expected uint64) error {
	return s.db.UpdateTx(func(tx portainer.Transaction) error {
		var record Record
		err := tx.GetObject(Bucket, []byte(catalogKey), &record)
		if err != nil && !errors.Is(err, dserrors.ErrObjectNotFound) {
			return err
		}
		if record.Version != expected {
			return ErrConflict
		}
		record.Metadata = Metadata{Reference: catalogKey, Version: expected + 1, UpdatedAt: time.Now().Unix()}
		record.Ciphertexts = [][]byte{s.aead.Seal(nil, nil, data, aad(catalogKey, record.Version))}
		return tx.UpdateObject(Bucket, []byte(catalogKey), &record)
	})
}

func (s *Store) each(fn func(*Record) error) error {
	return s.db.GetAllWithKeyPrefix(Bucket, []byte("secret://"+s.alias+"/"), &Record{}, func(obj any) (any, error) {
		record := obj.(*Record)
		if len(record.Ciphertexts) > 0 {
			if err := fn(record); err != nil {
				return nil, err
			}
		}
		return &Record{}, nil
	})
}

func (s *Store) List() ([]Metadata, error) {
	result := []Metadata{}
	err := s.each(func(r *Record) error { result = append(result, r.Metadata); return nil })
	return result, err
}

func aad(reference string, version uint64) []byte {
	return []byte(fmt.Sprintf("%s?version=%d", reference, version))
}

func (s *Store) open(record *Record, version uint64) ([]byte, error) {
	if version == 0 || version > record.Version || record.Version-version >= uint64(len(record.Ciphertexts)) {
		return nil, spec.ErrMissing
	}
	index := uint64(len(record.Ciphertexts)) - 1 - (record.Version - version)
	return s.aead.Open(nil, nil, record.Ciphertexts[index], aad(record.Reference, version))
}

func (s *Store) GetSecret(ctx context.Context, ref spec.Reference) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ref.Provider != s.alias {
		return nil, spec.ErrDenied
	}
	reference := "secret://" + s.alias + path.Join("/", ref.Path, ref.Key)
	var record Record
	err := s.db.GetObject(Bucket, []byte(reference), &record)
	if errors.Is(err, dserrors.ErrObjectNotFound) {
		return nil, spec.ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if record.Reference != reference {
		return nil, spec.ErrDenied
	}
	version := record.Version
	if ref.Version != "" && ref.Version != "latest" {
		version, err = strconv.ParseUint(ref.Version, 10, 64)
		if err != nil {
			return nil, spec.ErrMissing
		}
	}
	return s.open(&record, version)
}

// Write creates a secret at expected version zero, rotates the matching
// version, or deletes its entire value history when value is nil.
func (s *Store) Write(reference string, expected uint64, value *string) (Metadata, error) {
	return s.Update(reference, expected, value, nil)
}

// MetadataFor reads the current policy without decrypting a value.
func (s *Store) MetadataFor(reference string) (Metadata, error) {
	var record Record
	err := s.db.GetObject(Bucket, []byte(reference), &record)
	if errors.Is(err, dserrors.ErrObjectNotFound) {
		return Metadata{}, spec.ErrMissing
	}
	if err != nil {
		return Metadata{}, err
	}
	if record.Reference != reference || len(record.Ciphertexts) == 0 {
		return Metadata{}, spec.ErrMissing
	}
	return record.Metadata, nil
}

// Update keeps ownership and value changes atomic. Ownership-only updates
// do not create a new pinned version. Recreated names never inherit ownership.
func (s *Store) Update(reference string, expected uint64, value *string, access *AccessControl) (Metadata, error) {
	ref, err := spec.Parse(reference)
	if !access.Valid() {
		return Metadata{}, ErrInvalid
	}
	if err != nil || ref.Provider != s.alias || ref.Version != "" || (value == nil && expected == 0) || (value != nil && (len(*value) == 0 || len(*value) > MaxValue)) {
		return Metadata{}, ErrInvalid
	}
	var record Record
	err = s.db.UpdateTx(func(tx portainer.Transaction) error {
		key := []byte(reference)
		err := tx.GetObject(Bucket, key, &record)
		if errors.Is(err, dserrors.ErrObjectNotFound) {
			record.Reference = reference
		} else if err != nil {
			return err
		}
		if record.Reference != reference {
			return ErrInvalid
		}
		exists := len(record.Ciphertexts) > 0
		if (exists && (expected == 0 || record.Version != expected)) || (!exists && expected != 0) {
			return ErrConflict
		}
		if !exists || access != nil {
			record.AccessControl = access
		}
		if value == nil && access == nil {
			record.AccessControl = nil
			// Keep the high-water mark so a deleted pinned version can never resolve
			// to unrelated data after recreation at the same path.
			record.Ciphertexts = nil
		} else if value != nil {
			record.Version++
			sealed := s.aead.Seal(nil, nil, []byte(*value), aad(reference, record.Version))
			record.Ciphertexts = append(record.Ciphertexts, sealed)
		}
		record.UpdatedAt = time.Now().Unix()
		return tx.UpdateObject(Bucket, key, &record)
	})
	return record.Metadata, err
}
