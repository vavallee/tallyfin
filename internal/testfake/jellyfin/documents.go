package jellyfinfake

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"slices"
	"time"

	"github.com/vavallee/tallyfin/internal/testfake/fixture"
)

// The documents follow the field names of SessionInfoDto and its neighbours.
// They hold what Tallyfin reads, not everything Jellyfin sends.

type object = map[string]any

var serverID = fixture.ID(1_000_000)

const (
	ticksPerSecond = 10_000_000
	serverURL      = "http://jellyfin.example.invalid:8096"
)

func ticks(d time.Duration) int64 { return d.Nanoseconds() / (int64(time.Second) / ticksPerSecond) }

// document builds the body of a data route from the state.
func (f *Fake) document(route string, start, limit int) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch route {
	case "GET /System/Info/Public":
		return f.publicInfo(), nil
	case "GET /System/Info":
		info := f.publicInfo()
		info["OperatingSystem"] = ""
		return info, nil
	case "GET /System/Configuration":
		return object{"MinResumePct": 5, "MaxResumePct": 90, "MinResumeDurationSeconds": 300}, nil
	case "GET /System/Configuration/network":
		return object{"LocalNetworkSubnets": []string{"192.0.2.0/24"}, "KnownProxies": []string{}}, nil
	case "GET /Sessions":
		return f.sessions(), nil
	case "GET /Users":
		return f.users(), nil
	case "GET /Library/VirtualFolders":
		return f.libraries(), nil
	case "GET /Items":
		return f.items(start, limit), nil
	case "GET /Items/{id}/Ancestors":
		return []any{}, nil
	case "GET /System/ActivityLog/Entries":
		return object{"Items": []any{}, "TotalRecordCount": 0, "StartIndex": 0}, nil
	}
	return nil, fmt.Errorf("%s is not a data route", route)
}

func (f *Fake) publicInfo() object {
	return object{
		"Id": serverID, "ServerName": "synthetic server 1", "Version": string(f.version),
		"ProductName": "Jellyfin Server", "LocalAddress": serverURL, "StartupWizardCompleted": true,
	}
}

// sessionID is derived as the version derives it: from the client and device,
// and from 12.0 also the user.
func (f *Fake) sessionID(s Session) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(s.Client + "\x00" + s.DeviceID))
	if f.version == V12 {
		_, _ = hash.Write([]byte("\x00" + s.UserID))
	}
	return fixture.ID(hash.Sum64())
}

func (f *Fake) sessions() []object {
	out := make([]object, len(f.state.Sessions))
	for i, s := range f.state.Sessions {
		out[i] = f.session(s)
	}
	return out
}

func (f *Fake) session(s Session) object {
	now := f.now().UTC().Format(time.RFC3339Nano)
	state := object{"CanSeek": s.Item != nil, "IsPaused": s.Paused, "IsMuted": false, "RepeatMode": "RepeatNone"}
	doc := object{
		"Id": f.sessionID(s), "UserId": s.UserID, "UserName": s.User, "Client": s.Client, "DeviceName": s.Device,
		"DeviceId": s.DeviceID, "ApplicationVersion": "1.0.0", "RemoteEndPoint": s.Address, "ServerId": serverID,
		"LastActivityDate": now, "LastPlaybackCheckIn": now, "IsActive": true, "SupportsMediaControl": true,
		"SupportsRemoteControl": true, "HasCustomDeviceName": false, "PlayableMediaTypes": []string{"Video", "Audio"},
		"SupportedCommands": []string{}, "AdditionalUsers": []any{}, "NowPlayingQueue": []any{}, "PlayState": state,
	}
	if f.version != V12 {
		doc["NowPlayingQueueFullItems"] = []any{}
	}
	if s.Paused {
		doc["LastPausedDate"] = now
	}
	if s.Item != nil {
		f.playing(doc, state, s)
	}
	return doc
}

func (f *Fake) playing(doc, state object, s Session) {
	state["PositionTicks"], state["PlayMethod"], state["MediaSourceId"] = ticks(s.Position), "DirectPlay", s.Item.ID
	doc["NowPlayingItem"] = item(*s.Item)
	if !s.Transcoding {
		return
	}
	state["PlayMethod"] = "Transcode"
	doc["TranscodingInfo"] = object{
		"AudioCodec": "aac", "VideoCodec": "h264", "Container": "ts", "IsVideoDirect": false, "IsAudioDirect": false,
		"Bitrate": 4_000_000, "Width": 1280, "Height": 720, "AudioChannels": 2,
		"HardwareAccelerationType": "vaapi", "TranscodeReasons": []string{"VideoCodecNotSupported"},
	}
}

func item(i Item) object {
	return object{
		"Id": i.ID, "Name": i.Name, "Type": i.Type, "MediaType": "Video", "RunTimeTicks": ticks(i.Runtime),
		"ServerId": serverID,
	}
}

func (f *Fake) users() []object {
	out := make([]object, len(f.state.Users))
	for i, u := range f.state.Users {
		out[i] = object{
			"Id": u.ID, "Name": u.Name, "ServerId": serverID,
			"Policy": object{"IsAdministrator": u.Admin, "IsDisabled": false},
		}
	}
	return out
}

func (f *Fake) libraries() []object {
	out := make([]object, len(f.state.Libraries))
	for i, l := range f.state.Libraries {
		out[i] = object{"ItemId": l.ID, "Name": l.Name, "CollectionType": l.CollectionType, "Locations": slices.Clone(l.Locations)}
	}
	return out
}

func (f *Fake) items(start, limit int) object {
	start = min(start, len(f.state.Items))
	page := f.state.Items[start:]
	if limit > 0 {
		page = page[:min(limit, len(page))]
	}
	out := make([]object, len(page))
	for i, one := range page {
		out[i] = item(one)
	}
	return object{"Items": out, "TotalRecordCount": len(f.state.Items), "StartIndex": start}
}

func (f *Fake) replayed(route string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.documents[route]
	return body, ok
}

func (f *Fake) body(route string, start, limit int) ([]byte, error) {
	if body, ok := f.replayed(route); ok {
		return body, nil
	}
	doc, err := f.document(route, start, limit)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// Document is the body the fake serves for a data route.
func (f *Fake) Document(route string) ([]byte, error) { return f.body(route, 0, 0) }

func (f *Fake) data(route string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := f.body(route, queryNumber(r, "startIndex", 0), queryNumber(r, "limit", 0))
		writeBody(w, body, err)
	}
}

func writeBody(w http.ResponseWriter, body []byte, err error) {
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body) // #nosec G705 -- JSON from a test server to its test
}
