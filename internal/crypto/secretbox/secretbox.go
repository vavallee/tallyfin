// Package secretbox encrypts the secrets Tallyfin stores.
package secretbox

import "errors"

var (
	ErrDecrypt    = errors.New("decrypt")
	ErrUnknownKey = errors.New("unknown key")
)

type Key struct {
	ID       string
	Material []byte
}

type Binding struct {
	Type    string
	OwnerID int64
}

type Sealed struct {
	KeyID      string
	Ciphertext []byte
}

type Ring struct{}

func NewRing(...Key) (*Ring, error)                { return &Ring{}, nil }
func (*Ring) ActiveID() string                     { return "" }
func (*Ring) Seal([]byte, Binding) (Sealed, error) { return Sealed{Ciphertext: []byte{0}}, nil }
func (*Ring) Open(Sealed, Binding) ([]byte, error) { return nil, nil }
