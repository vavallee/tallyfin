package jellyfinfake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
)

// signIns are the tokens and Quick Connect requests of the users.
type signIns struct {
	mu     sync.Mutex
	issued int
	tokens map[string]bool
	quick  map[string]*quickConnect // by secret
}

type quickConnect struct {
	Secret        string
	Code          string
	Authenticated bool
	userID        string
}

func (s *signIns) valid(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[token]
}

func (s *signIns) next(prefix string) string {
	s.issued++
	return fmt.Sprintf("%s-%d", prefix, s.issued)
}

func (f *Fake) user(matches func(User) bool) (User, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := slices.IndexFunc(f.state.Users, matches); i >= 0 {
		return f.state.Users[i], true
	}
	return User{}, false
}

func (f *Fake) signIn(w http.ResponseWriter, u User) {
	f.signIns.mu.Lock()
	issued := f.signIns.next("synthetic-user-token")
	f.signIns.tokens[issued] = true
	f.signIns.mu.Unlock()
	body, err := json.Marshal(object{"AccessToken": issued, "ServerId": serverID, "User": object{"Id": u.ID, "Name": u.Name}})
	writeBody(w, body, err)
}

func (f *Fake) authenticateByName(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Pw string }
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in)
	u, found := f.user(func(u User) bool { return u.Name == in.Username && u.Password != "" && u.Password == in.Pw })
	if err != nil || !found {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.signIn(w, u)
}

func (f *Fake) initiateQuickConnect(w http.ResponseWriter, _ *http.Request) {
	f.signIns.mu.Lock()
	secret := f.signIns.next("synthetic-quick-connect")
	request := &quickConnect{Secret: secret, Code: fmt.Sprintf("%06d", f.signIns.issued)}
	f.signIns.quick[secret] = request
	body, err := json.Marshal(request) //nolint:gosec // G117: Quick Connect returns its secret to the caller
	f.signIns.mu.Unlock()
	writeBody(w, body, err)
}

func (f *Fake) quickConnectState(w http.ResponseWriter, r *http.Request) {
	f.signIns.mu.Lock()
	request, found := f.signIns.quick[r.URL.Query().Get("secret")]
	if !found {
		f.signIns.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	body, err := json.Marshal(request) //nolint:gosec // G117: Quick Connect returns its secret to the caller
	f.signIns.mu.Unlock()
	writeBody(w, body, err)
}

// Approve is the user accepting a Quick Connect code in their own client.
func (f *Fake) Approve(code, userID string) bool {
	f.signIns.mu.Lock()
	defer f.signIns.mu.Unlock()
	for _, request := range f.signIns.quick {
		if request.Code == code {
			request.Authenticated, request.userID = true, userID
			return true
		}
	}
	return false
}

func (f *Fake) authenticateWithQuickConnect(w http.ResponseWriter, r *http.Request) {
	var in struct{ Secret string }
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in)
	f.signIns.mu.Lock()
	var approved string
	if request, found := f.signIns.quick[in.Secret]; found && request.Authenticated {
		approved = request.userID
	}
	f.signIns.mu.Unlock()
	u, found := f.user(func(u User) bool { return u.ID == approved })
	if err != nil || approved == "" || !found {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.signIn(w, u)
}

func (f *Fake) logout(w http.ResponseWriter, r *http.Request) {
	f.signIns.mu.Lock()
	delete(f.signIns.tokens, token(r))
	f.signIns.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
