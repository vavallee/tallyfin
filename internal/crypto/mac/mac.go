// Package mac computes keyed hashes with a separate key per purpose.
package mac

type Purpose string

const (
	Sessions Purpose = "sessions"
	CSRF     Purpose = "csrf"
	Tokens   Purpose = "tokens"
	Setup    Purpose = "setup"
)

type Sum struct {
	KeyID string
	MAC   []byte
}

type Ring struct{}

func NewRing(...[]byte) (*Ring, error)         { return &Ring{}, nil }
func (*Ring) Sum(Purpose, []byte) Sum          { return Sum{} }
func (*Ring) Verify(Purpose, []byte, Sum) bool { return false }
