package web

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/history"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/settings"
)

// History reads the recorded plays.
type History interface {
	Plays(ctx context.Context, q history.Query) (history.Page, error)
	Play(ctx context.Context, account int64, id string) (history.Detail, error)
	Delete(ctx context.Context, ids []string) (int, error)
}

const (
	defaultPlays = 25
	maxPlays     = 200
	maxSearch    = 200
	// maxDeleted bounds one deletion.
	maxDeleted = 1000
)

var (
	playClasses = []string{"movie", "episode", "track", "audiobook", "book", "music_video", "video", "livetv"}
	decisions   = []string{"direct_play", "copy", "transcode"}
	uuidForm    = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
)

// params reads a query string, and remembers the first parameter that is not
// valid.
type params struct {
	values url.Values
	bad    string
}

func (p *params) refuse(name string) {
	if p.bad == "" {
		p.bad = name
	}
}

// text is a parameter that valid accepts; empty when absent.
func (p *params) text(name string, valid func(string) bool) string {
	value := p.values.Get(name)
	if value == "" || valid(value) {
		return value
	}
	p.refuse(name)
	return ""
}

func (p *params) number(name string, fallback, least, most int64) int64 {
	text := p.values.Get(name)
	if text == "" {
		return fallback
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < least || n > most {
		p.refuse(name)
		return fallback
	}
	return n
}

// count is a number that sizes a page.
func (p *params) count(name string, fallback, least, most int) int {
	text := p.values.Get(name)
	if text == "" {
		return fallback
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < least || n > most {
		p.refuse(name)
		return fallback
	}
	return n
}

func (p *params) boolean(name string, fallback bool) bool {
	switch p.values.Get(name) {
	case "":
		return fallback
	case "true":
		return true
	case "false":
		return false
	}
	p.refuse(name)
	return fallback
}

// day is the start of a date in a time zone; zero when absent.
func (p *params) day(name string, zone *time.Location) time.Time {
	text := p.values.Get(name)
	if text == "" {
		return time.Time{}
	}
	day, err := time.ParseInLocation(time.DateOnly, text, zone)
	if err != nil {
		p.refuse(name)
	}
	return day
}

func anyText(s string) bool { return len(s) <= maxSearch && !strings.ContainsRune(s, 0) }

func oneOf(set []string) func(string) bool {
	return func(s string) bool { return slices.Contains(set, s) }
}

// dates are the span the three date parameters select.
func (p *params) dates() (from, until time.Time) {
	zone := time.UTC
	if name := p.values.Get("timeZone"); name != "" {
		loaded, err := time.LoadLocation(name)
		if err != nil || name == "Local" {
			p.refuse("timeZone")
		} else {
			zone = loaded
		}
	}
	from, before := p.day("after", zone), p.day("before", zone)
	if !before.IsZero() {
		until = before.AddDate(0, 0, 1)
	}
	if exact := p.day("startDate", zone); !exact.IsZero() {
		from, until = exact, exact.AddDate(0, 0, 1)
	}
	return from, until
}

// playsQuery reads the filters, order and page of a listing. The caller's
// scope is not in the query string.
func playsQuery(values url.Values) (history.Query, error) {
	p := &params{values: values}
	const most = int64(1) << 62
	q := history.Query{
		Server:      p.number("serverId", 0, 1, most),
		UserID:      p.number("userId", 0, 1, most),
		Library:     p.number("libraryId", 0, 1, most),
		User:        p.text("user", anyText),
		Item:        p.text("itemId", anyText),
		Parent:      p.text("parentId", anyText),
		Grandparent: p.text("grandparentId", anyText),
		Decision:    p.text("decision", oneOf(decisions)),
		GroupID:     p.text("groupId", uuidForm.MatchString),
		Search:      p.text("search", anyText),

		Grouping:        p.boolean("grouping", true),
		IncludeActivity: p.boolean("includeActivity", true),
		IncludeArchived: p.boolean("includeArchived", false),
		Counted:         history.CountedOnly,

		Sort:       history.ByDate,
		Descending: true,
		Offset:     p.count("offset", 0, 0, math.MaxInt32),
		Limit:      p.count("limit", defaultPlays, 1, maxPlays),
	}
	q.From, q.Until = p.dates()
	if classes := values.Get("mediaType"); classes != "" {
		q.Classes = strings.Split(classes, ",")
		if slices.ContainsFunc(q.Classes, func(c string) bool { return !slices.Contains(playClasses, c) }) {
			p.refuse("mediaType")
		}
	}
	if provider := p.text("providerId", anyText); provider != "" {
		name, id, found := strings.Cut(provider, ":")
		if !found || name == "" || id == "" {
			p.refuse("providerId")
		}
		q.Provider, q.ProviderID = name, id
	}
	if c := history.Counted(p.text("counted", oneOf([]string{"true", "false", "all"}))); c != "" {
		q.Counted = c
	}
	if s := history.Sort(values.Get("sort")); s != "" {
		if !s.Valid() {
			p.refuse("sort")
		}
		q.Sort = s
	}
	switch p.text("order", oneOf([]string{"asc", "desc"})) {
	case "asc":
		q.Descending = false
	}
	if p.bad != "" {
		return history.Query{}, invalidField(p.bad, errors.New("not a valid value"))
	}
	return q, nil
}

func (d Deps) playRoutes() []inbound.Route {
	reading := func(path string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: path, Handle: handle,
			Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "history:read", Data: authz.OwnData,
		}
	}
	return []inbound.Route{
		reading("/api/v1/plays", d.listPlays),
		reading("/api/v1/plays/{id}", d.getPlay),
		{Method: http.MethodDelete, Path: "/api/v1/plays", Handle: d.deletePlays, BodyCap: 64 << 10,
			Scope: "history:write", Data: authz.NoData, Audit: "history.deleted"},
	}
}

// scopeAccount is the account a caller's history is limited to; zero for none.
func scopeAccount(p authz.Principal) int64 {
	if p.Role == authz.User {
		return p.AccountID
	}
	return 0
}

type playResponse struct {
	ID            string          `json:"id"`
	GroupID       string          `json:"groupId,omitempty"`
	GroupCount    int             `json:"groupCount"`
	PlayIDs       []string        `json:"playIds"`
	ServerID      int64           `json:"serverId"`
	UserID        int64           `json:"userId"`
	User          string          `json:"user"`
	FriendlyName  string          `json:"friendlyName,omitempty"`
	UserArchived  bool            `json:"userArchived"`
	LibraryID     int64           `json:"libraryId,omitempty"`
	ItemID        string          `json:"itemId"`
	Title         string          `json:"title"`
	Item          json.RawMessage `json:"item"`
	MediaType     string          `json:"mediaType"`
	Client        string          `json:"client,omitempty"`
	ClientVersion string          `json:"clientVersion,omitempty"`
	DeviceName    string          `json:"deviceName,omitempty"`
	DeviceType    string          `json:"deviceType,omitempty"`
	Address       string          `json:"address,omitempty"`
	Network       string          `json:"network,omitempty"`
	StartedAt     time.Time       `json:"startedAt"`
	StoppedAt     *time.Time      `json:"stoppedAt"`
	PlayMs        int64           `json:"playMs"`
	PausedMs      int64           `json:"pausedMs"`
	Percent       *float64        `json:"percent"`
	Watched       bool            `json:"watched"`
	Counted       bool            `json:"counted"`
	Open          bool            `json:"open"`
	Decision      string          `json:"decision"`
	LiveChannel   string          `json:"liveChannel,omitempty"`
	LiveProgram   string          `json:"liveProgram,omitempty"`
}

func describePlay(p authz.Principal, r history.Row) playResponse {
	out := playResponse{
		ID: r.ID, GroupID: r.GroupID, GroupCount: len(r.PlayIDs), PlayIDs: r.PlayIDs, ServerID: r.Server,
		UserID: r.UserID, User: r.User, FriendlyName: r.FriendlyName, UserArchived: r.UserArchived,
		LibraryID: r.Library, ItemID: r.ItemID, Title: r.Title, Item: r.Snapshot, MediaType: r.Class,
		Client: r.Client, ClientVersion: r.ClientVersion, DeviceName: r.DeviceName, DeviceType: r.DeviceType,
		Network: r.Network, StartedAt: r.StartedAt, StoppedAt: r.StoppedAt, PlayMs: r.PlayMs, PausedMs: r.PausedMs,
		Percent: r.Percent, Watched: r.Watched, Counted: r.Counted, Open: r.Open, Decision: r.Decision,
		LiveChannel: r.LiveChannel, LiveProgram: r.LiveProgram,
	}
	if p.Role != authz.User {
		out.Address = r.Address
	}
	return out
}

// groupByDefault is the history setting; on when it cannot be read.
func (d Deps) groupByDefault(ctx context.Context) bool {
	if d.Settings == nil {
		return true
	}
	value, err := d.Settings.Value(ctx, settings.GroupHistory)
	on, ok := value.(bool)
	return err != nil || !ok || on
}

func (d Deps) listPlays(w http.ResponseWriter, r *http.Request) error {
	principal := inbound.PrincipalFrom(r.Context())
	q, err := playsQuery(r.URL.Query())
	if err != nil {
		return err
	}
	if r.URL.Query().Get("grouping") == "" {
		q.Grouping = d.groupByDefault(r.Context())
	}
	q.Account, q.SearchAddresses = scopeAccount(principal), principal.Role != authz.User
	page, err := d.History.Plays(r.Context(), q)
	if err != nil {
		return err
	}
	items := make([]playResponse, len(page.Rows))
	for i, row := range page.Rows {
		items[i] = describePlay(principal, row)
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Items              []playResponse `json:"items"`
		Total              int            `json:"total"`
		Filtered           int            `json:"filtered"`
		DurationMs         int64          `json:"durationMs"`
		FilteredDurationMs int64          `json:"filteredDurationMs"`
	}{items, page.Total, page.Filtered, page.DurationMs, page.FilteredDuration})
}

type playStreamResponse struct {
	Kind             string          `json:"kind"`
	Segment          int             `json:"segment"`
	From             time.Time       `json:"from"`
	To               *time.Time      `json:"to"`
	Source           json.RawMessage `json:"source"`
	Delivered        json.RawMessage `json:"delivered"`
	Decision         string          `json:"decision,omitempty"`
	TranscodeReasons []string        `json:"transcodeReasons"`
	Hardware         string          `json:"hardware,omitempty"`
}

type playChangeResponse struct {
	At            time.Time       `json:"at"`
	PositionTicks *int64          `json:"positionTicks"`
	Changes       json.RawMessage `json:"changes"`
	Cause         string          `json:"cause"`
}

type playDetailResponse struct {
	playResponse
	UnobservedMs  int64                `json:"unobservedMs"`
	PauseCount    int                  `json:"pauseCount"`
	StartTicks    *int64               `json:"startPositionTicks"`
	FinalTicks    *int64               `json:"finalPositionTicks"`
	RunTicks      *int64               `json:"runtimeTicks"`
	MediaSourceID string               `json:"mediaSourceId,omitempty"`
	EndReason     string               `json:"endReason,omitempty"`
	Streams       []playStreamResponse `json:"streams"`
	Changes       []playChangeResponse `json:"changes"`
	Participants  []string             `json:"participants"`
}

var errNoSuchPlay = &inbound.Problem{Status: http.StatusNotFound, Code: "play_not_found", Detail: "No such play."}

func (d Deps) getPlay(w http.ResponseWriter, r *http.Request) error {
	principal := inbound.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if !uuidForm.MatchString(id) {
		return errNoSuchPlay
	}
	found, err := d.History.Play(r.Context(), scopeAccount(principal), id)
	if errors.Is(err, history.ErrNotFound) {
		return errNoSuchPlay
	}
	if err != nil {
		return err
	}
	out := playDetailResponse{
		playResponse: describePlay(principal, found.Row), UnobservedMs: found.UnobservedMs,
		PauseCount: found.PauseCount, StartTicks: found.StartTicks, FinalTicks: found.FinalTicks,
		RunTicks: found.RunTicks, MediaSourceID: found.MediaSourceID, EndReason: found.EndReason,
		Streams: make([]playStreamResponse, len(found.Streams)),
		Changes: make([]playChangeResponse, len(found.Changes)), Participants: []string{},
	}
	for i, s := range found.Streams {
		out.Streams[i] = playStreamResponse(s)
	}
	for i, c := range found.Changes {
		out.Changes[i] = playChangeResponse(c)
	}
	// Who else watched is not for a user to learn.
	if principal.Role != authz.User {
		out.Participants = append(out.Participants, found.Participants...)
	}
	return inbound.WriteJSON(w, http.StatusOK, out)
}

func (d Deps) deletePlays(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	notUUID := func(id string) bool { return !uuidForm.MatchString(id) }
	if len(in.IDs) == 0 || len(in.IDs) > maxDeleted || slices.ContainsFunc(in.IDs, notUUID) {
		return invalidField("ids", errors.New("from 1 to 1000 play ids"))
	}
	deleted, err := d.History.Delete(r.Context(), in.IDs)
	if err != nil {
		return err
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: strconv.Itoa(deleted) + " plays"})
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Deleted int `json:"deleted"`
	}{deleted})
}
