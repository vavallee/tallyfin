package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/domain/stats"
	"github.com/vavallee/tallyfin/internal/history"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/statistics"
)

// Statistics counts the recorded plays. The query says which.
type Statistics interface {
	Ranked(ctx context.Context, q history.Query, by statistics.Dimension, order statistics.Order, split bool,
		limit int) ([]statistics.Rank, error)
	LastWatched(ctx context.Context, q history.Query, limit int) ([]statistics.Watched, error)
	Series(ctx context.Context, q history.Query, bucket stats.Bucket, by statistics.Dimension,
		zone string) ([]statistics.Point, error)
	Sizes(ctx context.Context, q history.Query, delivered bool) ([]statistics.Size, error)
	Streams(ctx context.Context, q history.Query, from, until, now time.Time, add func(stats.Interval)) error
	Shelves(ctx context.Context, q history.Query) ([]statistics.Shelf, error)
	RecentlyAdded(ctx context.Context, q history.Query, kinds []string, limit int) ([]statistics.Added, error)
	Preferences(ctx context.Context, account int64) (statistics.Preferences, error)
	Totals(ctx context.Context, q history.Query, since []time.Time) ([]statistics.Totals, error)
}

const (
	defaultDays   = 30
	defaultMonths = 12
	defaultRows   = 10
	maxRows       = 50
	maxDays       = 3660
)

var weekdays = map[string]time.Weekday{
	"monday": time.Monday, "saturday": time.Saturday, "sunday": time.Sunday,
}

// period is the plays a request counts, over whole days of a time zone.
type period struct {
	query       history.Query // without dates
	from, until time.Time     // local midnights; until is after the last day
	zone        *time.Location
	weekStart   time.Weekday
	metric      statistics.Order
}

// dated is the query limited to the period.
func (p period) dated() history.Query {
	q := p.query
	q.From, q.Until = p.from, p.until
	return q
}

func (p period) last() time.Time { return p.until.AddDate(0, 0, -1) }

// zoneNamed is a time zone of the IANA database.
func zoneNamed(name string) (*time.Location, bool) {
	if name == "" || name == "Local" {
		return nil, false
	}
	zone, err := time.LoadLocation(name)
	return zone, err == nil
}

func (d Deps) setting(ctx context.Context, key string) string {
	if d.Settings == nil {
		return ""
	}
	value, err := d.Settings.Value(ctx, key)
	text, _ := value.(string)
	if err != nil {
		return ""
	}
	return text
}

// clock is how the caller reads dates: as the request says, else the account,
// else the instance (L18).
func (d Deps) clock(ctx context.Context, p *params, account int64) (*time.Location, time.Weekday, error) {
	preferences, err := d.Statistics.Preferences(ctx, account)
	if err != nil {
		return nil, 0, err
	}
	zone := time.UTC
	for _, name := range []string{d.setting(ctx, settings.TimeZone), preferences.TimeZone} {
		if loaded, ok := zoneNamed(name); ok {
			zone = loaded
		}
	}
	if asked := p.values.Get("timeZone"); asked != "" {
		loaded, ok := zoneNamed(asked)
		if !ok {
			p.refuse("timeZone")
		} else {
			zone = loaded
		}
	}
	weekStart := time.Monday
	asked := p.text("weekStart", func(s string) bool { _, ok := weekdays[s]; return ok })
	for _, name := range []string{d.setting(ctx, settings.WeekStart), preferences.WeekStart, asked} {
		if day, ok := weekdays[name]; ok {
			weekStart = day
		}
	}
	return zone, weekStart, nil
}

// period reads the parameters every statistics route has. months is the span
// when no dates are given; zero for days.
func (d Deps) period(r *http.Request, months int) (period, *params, error) {
	principal := inbound.PrincipalFrom(r.Context())
	p := &params{values: r.URL.Query()}
	const most = int64(1) << 62
	out := period{
		metric: statistics.ByPlays,
		query: history.Query{
			Account: scopeAccount(principal),
			Server:  p.number("serverId", 0, 1, most), UserID: p.number("userId", 0, 1, most),
			Library: p.number("libraryId", 0, 1, most), Counted: history.CountedOnly,
			IncludeArchived: p.boolean("includeArchived", false), Grouping: p.boolean("grouping", d.groupByDefault(r.Context())),
		},
	}
	if p.text("metric", oneOf([]string{"plays", "duration"})) == "duration" {
		out.metric = statistics.ByDuration
	}
	if classes := p.values.Get("mediaType"); classes != "" {
		out.query.Classes = strings.Split(classes, ",")
		if slices.ContainsFunc(out.query.Classes, func(c string) bool { return !slices.Contains(playClasses, c) }) {
			p.refuse("mediaType")
		}
	}
	zone, weekStart, err := d.clock(r.Context(), p, principal.AccountID)
	if err != nil {
		return out, p, err
	}
	out.zone, out.weekStart = zone, weekStart
	out.from, out.until = p.span(zone, months)
	if p.bad != "" {
		return out, p, p.problem()
	}
	return out, p, nil
}

var errNotValid = errors.New("not a valid value")

func (p *params) problem() error { return invalidField(p.bad, errNotValid) }

// span is the days from after to before, both included. Without them it is the
// last days, or months, up to today.
func (p *params) span(zone *time.Location, months int) (from, until time.Time) {
	last := p.day("before", zone)
	if last.IsZero() {
		y, m, d := time.Now().In(zone).Date()
		last = time.Date(y, m, d, 0, 0, 0, 0, zone)
	}
	until = last.AddDate(0, 0, 1)
	from = p.day("after", zone)
	days := p.count("days", 0, 1, maxDays)
	switch {
	case !from.IsZero():
	case days > 0 || months == 0:
		if days == 0 {
			days = defaultDays
		}
		from = until.AddDate(0, 0, -days)
	default:
		from = time.Date(last.Year(), last.Month()-time.Month(months-1), 1, 0, 0, 0, 0, zone)
	}
	if !from.Before(until) || from.Before(until.AddDate(0, 0, -maxDays-1)) {
		p.refuse("after")
	}
	return from, until
}

func (d Deps) statsRoutes() []inbound.Route {
	reading := func(path string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: "/api/v1/stats/" + path, Handle: handle,
			Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "stats:read", Data: authz.OwnData,
		}
	}
	return append(d.entityStatsRoutes(), []inbound.Route{
		reading("home", d.homeStats), reading("series", d.seriesStats), reading("top", d.topStats),
		reading("concurrency", d.concurrencyStats),
	}...)
}

type rankResponse struct {
	ServerID   int64          `json:"serverId,omitempty"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Plays      int            `json:"plays"`
	DurationMs int64          `json:"durationMs"`
	Users      int            `json:"users,omitempty"`
	LastPlayed *time.Time     `json:"lastPlayed,omitempty"`
	Split      map[string]int `json:"split,omitempty"`
}

func describeRanks(ranks []statistics.Rank) []rankResponse {
	out := make([]rankResponse, len(ranks))
	for i, r := range ranks {
		out[i] = rankResponse{
			ServerID: r.Server, ID: r.ID, Name: r.Name, Plays: r.Plays, DurationMs: r.DurationMs, Users: r.Users,
			Split: r.Split,
		}
		if !r.LastPlayed.IsZero() {
			out[i].LastPlayed = &r.LastPlayed
		}
	}
	return out
}

// homeCard computes one card of the home page.
type homeCard func(d Deps, ctx context.Context, p period, rows int) (any, error)

func ranked(by statistics.Dimension, popular bool) homeCard {
	return func(d Deps, ctx context.Context, p period, rows int) (any, error) {
		order := p.metric
		if popular {
			order = statistics.ByUsers
		}
		ranks, err := d.Statistics.Ranked(ctx, p.dated(), by, order, false, rows)
		return describeRanks(ranks), err
	}
}

var homeCards = map[string]homeCard{
	"top_movies": ranked(statistics.Movie, false), "popular_movies": ranked(statistics.Movie, true),
	"top_tv": ranked(statistics.Show, false), "popular_tv": ranked(statistics.Show, true),
	"top_music": ranked(statistics.Artist, false), "popular_music": ranked(statistics.Artist, true),
	"top_libraries": ranked(statistics.Library, false), "top_users": ranked(statistics.User, false),
	"top_platforms": ranked(statistics.Client, false),
	"last_watched":  Deps.lastWatched, "most_concurrent": Deps.mostConcurrent,
	"libraries": Deps.libraryCounts, "recently_added": Deps.recentlyAdded,
}

type watchedResponse struct {
	ServerID int64     `json:"serverId"`
	ItemID   string    `json:"itemId"`
	Name     string    `json:"name"`
	Series   string    `json:"series,omitempty"`
	User     string    `json:"user"`
	At       time.Time `json:"at"`
}

func (d Deps) lastWatched(ctx context.Context, p period, rows int) (any, error) {
	found, err := d.Statistics.LastWatched(ctx, p.dated(), rows)
	out := make([]watchedResponse, len(found))
	for i, w := range found {
		out[i] = watchedResponse{w.Server, w.ItemID, w.Name, w.Series, w.User, w.At}
	}
	return out, err
}

type libraryResponse struct {
	ID       int64          `json:"id"`
	ServerID int64          `json:"serverId"`
	Name     string         `json:"name"`
	Counts   map[string]int `json:"counts"`
}

func (d Deps) libraryCounts(ctx context.Context, p period, _ int) (any, error) {
	found, err := d.Statistics.Shelves(ctx, p.query)
	out := make([]libraryResponse, len(found))
	for i, s := range found {
		out[i] = libraryResponse{s.ID, s.Server, s.Name, s.Counts}
	}
	return out, err
}

// addedKinds are the items that count as new, by the media type they are of.
var addedKinds = map[string]string{
	"movie": "Movie", "episode": "Episode", "track": "Audio", "audiobook": "AudioBook", "book": "Book",
	"music_video": "MusicVideo", "video": "Video",
}

type addedResponse struct {
	ServerID int64     `json:"serverId"`
	ItemID   string    `json:"itemId"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Library  string    `json:"library"`
	Series   string    `json:"series,omitempty"`
	At       time.Time `json:"at"`
}

func (d Deps) recentlyAdded(ctx context.Context, p period, rows int) (any, error) {
	classes := p.query.Classes
	if len(classes) == 0 {
		classes = []string{"movie", "episode", "track", "audiobook", "book", "music_video", "video"}
	}
	kinds := []string{}
	for _, class := range classes {
		if kind := addedKinds[class]; kind != "" {
			kinds = append(kinds, kind)
		}
	}
	found, err := d.Statistics.RecentlyAdded(ctx, p.query, kinds, rows)
	out := make([]addedResponse, len(found))
	for i, a := range found {
		out[i] = addedResponse{a.Server, a.ItemID, a.Name, a.Kind, a.Library, a.Series, a.At}
	}
	return out, err
}

type peakResponse struct {
	Count int        `json:"count"`
	At    *time.Time `json:"at"`
}

type peaksResponse struct {
	All        peakResponse `json:"all"`
	DirectPlay peakResponse `json:"directPlay"`
	Copy       peakResponse `json:"copy"`
	Transcode  peakResponse `json:"transcode"`
}

func describePeak(p stats.Peak) peakResponse {
	if p.Count == 0 {
		return peakResponse{}
	}
	at := p.At.UTC()
	return peakResponse{p.Count, &at}
}

func describePeaks(c stats.Concurrency) peaksResponse {
	return peaksResponse{
		All: describePeak(c.Peak), DirectPlay: describePeak(c.Classes["direct_play"]),
		Copy: describePeak(c.Classes["copy"]), Transcode: describePeak(c.Classes["transcode"]),
	}
}

// concurrency measures the streams of a period in buckets starting at starts.
// A play still going counts (L16).
func (d Deps) concurrency(ctx context.Context, p period, starts []time.Time) (stats.Concurrency, error) {
	q := p.query
	q.IncludeActivity, q.Grouping = true, false
	meter := stats.NewMeter(p.from, starts)
	err := d.Statistics.Streams(ctx, q, p.from, p.until, time.Now(), meter.Add)
	return meter.Result(), err
}

func (d Deps) mostConcurrent(ctx context.Context, p period, _ int) (any, error) {
	measured, err := d.concurrency(ctx, p, nil)
	return describePeaks(measured), err
}

func (d Deps) homeStats(w http.ResponseWriter, r *http.Request) error {
	p, query, err := d.period(r, 0)
	if err != nil {
		return err
	}
	rows := query.count("rows", defaultRows, 1, maxRows)
	one := query.text("card", func(name string) bool { return homeCards[name] != nil })
	if query.bad != "" {
		return query.problem()
	}
	cards := map[string]any{}
	for name, card := range homeCards {
		if one != "" && name != one {
			continue
		}
		if cards[name], err = card(d, r.Context(), p, rows); err != nil {
			return err
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		After  string         `json:"after"`
		Before string         `json:"before"`
		Cards  map[string]any `json:"cards"`
	}{p.from.Format(time.DateOnly), p.last().Format(time.DateOnly), cards})
}

type lineResponse struct {
	Name       string  `json:"name"`
	Plays      []int   `json:"plays"`
	DurationMs []int64 `json:"durationMs,omitempty"`
}

var buckets = []string{string(stats.Day), string(stats.Month), string(stats.Hour), string(stats.Weekday)}

func (d Deps) seriesStats(w http.ResponseWriter, r *http.Request) error {
	months := 0
	if r.URL.Query().Get("bucket") == string(stats.Month) {
		months = defaultMonths
	}
	p, query, err := d.period(r, months)
	if err != nil {
		return err
	}
	bucket := stats.Bucket(query.text("bucket", oneOf(buckets)))
	if bucket == "" {
		bucket = stats.Day
	}
	by := statistics.Dimension(query.text("dimension", oneOf([]string{"media_type", "decision"})))
	if by == "" {
		by = statistics.MediaType
	}
	if query.bad != "" {
		return query.problem()
	}
	points, err := d.Statistics.Series(r.Context(), p.dated(), bucket, by, p.zone.String())
	if err != nil {
		return err
	}
	labels := stats.Labels(bucket, p.from, p.last(), p.weekStart)
	position := make(map[string]int, len(labels))
	for i, label := range labels {
		position[label] = i
	}
	lines := map[string]*lineResponse{}
	for _, point := range points {
		line := lines[point.Name]
		if line == nil {
			line = &lineResponse{Name: point.Name, Plays: make([]int, len(labels)), DurationMs: make([]int64, len(labels))}
			lines[point.Name] = line
		}
		if i, ok := position[point.Label]; ok {
			line.Plays[i], line.DurationMs[i] = point.Plays, point.DurationMs
		}
	}
	out := make([]lineResponse, 0, len(lines))
	for _, line := range lines {
		out = append(out, *line)
	}
	slices.SortFunc(out, func(a, b lineResponse) int { return strings.Compare(a.Name, b.Name) })
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Labels []string       `json:"labels"`
		Series []lineResponse `json:"series"`
	}{labels, out})
}

var topDimensions = []string{"client", "user", "source_resolution", "delivered_resolution"}

func (d Deps) topStats(w http.ResponseWriter, r *http.Request) error {
	p, query, err := d.period(r, 0)
	if err != nil {
		return err
	}
	rows := query.count("rows", defaultRows, 1, maxRows)
	dimension := query.text("dimension", oneOf(topDimensions))
	split := query.text("split", oneOf([]string{"decision"})) != ""
	if dimension == "" {
		query.refuse("dimension")
	}
	if query.bad != "" {
		return query.problem()
	}
	var ranks []statistics.Rank
	switch dimension {
	case "client", "user":
		ranks, err = d.Statistics.Ranked(r.Context(), p.dated(), statistics.Dimension(dimension), p.metric, split, rows)
	default:
		var sizes []statistics.Size
		sizes, err = d.Statistics.Sizes(r.Context(), p.dated(), dimension == "delivered_resolution")
		ranks = byResolution(sizes, p.metric, split, rows)
	}
	if err != nil {
		return err
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Rows []rankResponse `json:"rows"`
	}{describeRanks(ranks)})
}

// byResolution ranks picture sizes by the class they fall in.
func byResolution(sizes []statistics.Size, order statistics.Order, split bool, rows int) []statistics.Rank {
	classes := map[string]*statistics.Rank{}
	for _, size := range sizes {
		name := stats.Resolution(size.Width, size.Height)
		if name == "" {
			continue
		}
		rank := classes[name]
		if rank == nil {
			rank = &statistics.Rank{ID: name, Name: name}
			if split {
				rank.Split = map[string]int{"direct_play": 0, "copy": 0, "transcode": 0}
			}
			classes[name] = rank
		}
		rank.Plays += size.Plays
		rank.DurationMs += size.DurationMs
		if split {
			rank.Split[size.Decision] += size.Plays
		}
	}
	out := make([]statistics.Rank, 0, len(classes))
	for _, rank := range classes {
		out = append(out, *rank)
	}
	amount := func(r statistics.Rank) int64 {
		if order == statistics.ByDuration {
			return r.DurationMs
		}
		return int64(r.Plays)
	}
	slices.SortFunc(out, func(a, b statistics.Rank) int {
		if n := amount(b) - amount(a); n != 0 {
			return int(min(max(n, -1), 1))
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(len(out), rows)]
}

func (d Deps) concurrencyStats(w http.ResponseWriter, r *http.Request) error {
	p, query, err := d.period(r, 0)
	if err != nil {
		return err
	}
	if query.text("bucket", oneOf([]string{string(stats.Day)})); query.bad != "" {
		return query.problem()
	}
	starts := stats.DayStarts(p.from, p.until)
	measured, err := d.concurrency(r.Context(), p, starts)
	if err != nil {
		return err
	}
	var lines []lineResponse
	for _, class := range []string{"direct_play", "copy", "transcode", "all"} {
		line := lineResponse{Name: class, Plays: make([]int, len(starts))}
		for i, level := range measured.Buckets {
			line.Plays[i] = level.Classes[class]
			if class == "all" {
				line.Plays[i] = level.All
			}
		}
		lines = append(lines, line)
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Labels []string       `json:"labels"`
		Series []lineResponse `json:"series"`
		Peak   peaksResponse  `json:"peak"`
	}{stats.Labels(stats.Day, p.from, p.last(), p.weekStart), lines, describePeaks(measured)})
}
