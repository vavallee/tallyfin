package jellyfinfake

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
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
func (f *Fake) document(route string, query url.Values) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	start, limit := queryNumber(query, "startIndex"), queryNumber(query, "limit")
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
		return f.items(query, start, limit), nil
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
	doc := object{
		"Id": i.ID, "Name": i.Name, "Type": i.Type, "MediaType": "Video", "RunTimeTicks": ticks(i.Runtime),
		"ServerId": serverID,
	}
	for name, id := range map[string]string{"SeriesId": i.Series, "SeasonId": i.Season, "AlbumId": i.Album, "ExtraType": i.ExtraType, "Path": i.Path} {
		if id != "" {
			doc[name] = id
		}
	}
	for name, n := range map[string]int{"IndexNumber": i.Index, "ParentIndexNumber": i.ParentIndex} {
		if n != 0 {
			doc[name] = n
		}
	}
	if len(i.ProviderIDs) > 0 {
		doc["ProviderIds"] = i.ProviderIDs
	}
	if !i.Created.IsZero() {
		doc["DateCreated"] = i.Created.UTC().Format(time.RFC3339Nano)
	}
	if len(i.Sources) > 0 {
		doc["MediaSources"] = sources(i.Sources)
	}
	return doc
}

func sources(held []Source) []object {
	out := make([]object, len(held))
	for i, s := range held {
		out[i] = object{
			"Id": s.ID, "Container": s.Container, "Size": s.Size,
			"MediaStreams": []object{{"Index": 0, "Type": "Video", "Codec": s.VideoCodec}},
		}
	}
	return out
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

// selected are the items a query asks for. 10.11 ignores minDateLastSaved from
// an API key (ROADMAP.md, M1.1 findings).
func (f *Fake) selected(query url.Values) []Item {
	parent := query.Get("parentId")
	since, err := time.Parse(time.RFC3339, query.Get("minDateLastSaved"))
	bySave := err == nil && f.version != V1011
	out := slices.DeleteFunc(slices.Clone(f.state.Items), func(i Item) bool {
		return parent != "" && i.Library != parent || bySave && i.Saved.Before(since)
	})
	if query.Get("sortBy") == "DateCreated" {
		direction := 1
		if query.Get("sortOrder") == "Descending" {
			direction = -1
		}
		slices.SortStableFunc(out, func(a, b Item) int { return direction * a.Created.Compare(b.Created) })
	}
	return out
}

func (f *Fake) items(query url.Values, start, limit int) object {
	all := f.selected(query)
	start = min(start, len(all))
	page := all[start:]
	if limit > 0 {
		page = page[:min(limit, len(page))]
	}
	out := make([]object, len(page))
	for i, one := range page {
		out[i] = item(one)
	}
	return object{"Items": out, "TotalRecordCount": len(all), "StartIndex": start}
}

func (f *Fake) replayed(route string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.documents[route]
	return body, ok
}

func (f *Fake) body(route string, query url.Values) ([]byte, error) {
	if body, ok := f.replayed(route); ok {
		return body, nil
	}
	doc, err := f.document(route, query)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// Document is the body the fake serves for a data route.
func (f *Fake) Document(route string) ([]byte, error) { return f.body(route, nil) }

func (f *Fake) data(route string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := f.body(route, r.URL.Query())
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
