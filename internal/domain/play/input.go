package play

// Input is something that happened to the connection with one server.
type Input interface{ input() }

// Snapshot is the full list of a server's sessions.
type Snapshot struct {
	Sessions []Session
	// Pushed says the websocket sent it, rather than a poll.
	Pushed bool
}

// SocketLost says the websocket closed.
type SocketLost struct{}

// Unreachable says the server still cannot be reached: a poll failed, or time
// passed with no way to ask.
type Unreachable struct{}

// ServerRestarting says the server announced a restart or a shutdown.
type ServerRestarting struct{}

// TallyfinStarted says the state was loaded from storage after a start.
type TallyfinStarted struct{}

// AdminClose says an administrator closed the server's open plays.
type AdminClose struct{}

func (Snapshot) input()         {}
func (SocketLost) input()       {}
func (Unreachable) input()      {}
func (ServerRestarting) input() {}
func (TallyfinStarted) input()  {}
func (AdminClose) input()       {}
