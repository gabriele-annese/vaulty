package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("segreto non trovato")
	ErrExists   = errors.New("id già esistente")
)

type Store interface {
	Put(ctx context.Context, id, payload string, ttl time.Duration) error
	Take(ctx context.Context, id string) (string, error)
}
