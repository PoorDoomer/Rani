package identity

import (
	"crypto/rand"
	"sync"
)

// RotatingSecret holds a 32-byte random secret that can be rotated in place
// under a mutex. Old secret bytes are zeroed on rotation.
type RotatingSecret struct {
	mu      sync.RWMutex
	current []byte
}

// NewRotatingSecret creates a RotatingSecret initialized with 32 random bytes.
func NewRotatingSecret() (*RotatingSecret, error) {
	r := &RotatingSecret{}
	if err := r.Rotate(); err != nil {
		return nil, err
	}
	return r, nil
}

// Current returns a copy of the active secret. The copy is safe for the caller
// to retain; mutating it does not affect the rotating secret.
func (r *RotatingSecret) Current() []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.current == nil {
		return nil
	}
	out := make([]byte, len(r.current))
	copy(out, r.current)
	return out
}

// Rotate replaces the active secret with fresh random bytes.
func (r *RotatingSecret) Rotate() error {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	r.mu.Lock()
	if r.current != nil {
		for i := range r.current {
			r.current[i] = 0
		}
	}
	r.current = buf
	r.mu.Unlock()
	return nil
}
