package play

import (
	"slices"
	"strconv"
	"strings"
)

// fields are the values whose change makes a new segment. Estimates that move
// with every report are not among them.
func (p Projection) fields() []FieldChange {
	out := []FieldChange{
		{Field: "play_method", After: p.PlayMethod},
		{Field: "media_source", After: p.MediaSourceID},
		{Field: "container", After: p.DeliveredContainer},
		{Field: "transcode_reasons", After: strings.Join(p.TranscodeReasons, ",")},
		{Field: "hw_setting", After: p.ServerHWSetting},
	}
	for _, t := range []struct {
		name  string
		track *Selected
	}{{"video", p.Video}, {"audio", p.Audio}, {"subtitle", p.Subtitle}} {
		out = append(out, t.track.fields(t.name)...)
	}
	return out
}

func (t *Selected) fields(name string) []FieldChange {
	var index, decision, codec, size string
	if t != nil {
		decision, codec = string(t.Decision), t.Delivered.Codec
		if t.Source != nil {
			index = strconv.Itoa(t.Source.Index)
		}
		if t.Delivered.Width != nil && t.Delivered.Height != nil {
			size = strconv.Itoa(*t.Delivered.Width) + "x" + strconv.Itoa(*t.Delivered.Height)
		}
	}
	return []FieldChange{
		{Field: name + "_track", After: index},
		{Field: name + "_decision", After: decision},
		{Field: name + "_codec", After: codec},
		{Field: name + "_resolution", After: size},
	}
}

func differences(before, after Projection) []FieldChange {
	var out []FieldChange
	old := before.fields()
	for i, f := range after.fields() {
		if old[i].After != f.After {
			out = append(out, FieldChange{Field: f.Field, Before: old[i].After, After: f.After})
		}
	}
	return out
}

// cause names the change that most likely brought the others about.
func cause(fields []FieldChange) ChangeCause {
	for _, c := range []struct {
		field string
		cause ChangeCause
	}{
		{"media_source", CauseMediaSource},
		{"audio_track", CauseAudio},
		{"subtitle_track", CauseSubtitle},
		{"play_method", CausePlayMethod},
	} {
		if slices.ContainsFunc(fields, func(f FieldChange) bool { return f.Field == c.field }) {
			return c.cause
		}
	}
	return CauseTranscode
}

// decisionChanged is what on_change announces (L15). A value that only now
// became known, or is no longer reported, is not a change of decision.
func decisionChanged(fields []FieldChange) bool {
	return slices.ContainsFunc(fields, func(f FieldChange) bool {
		decides := f.Field == "play_method" || strings.HasSuffix(f.Field, "_decision")
		return decides && f.Before != "" && f.After != ""
	})
}

// silent says s transcodes as before but reports no job this time, which is no
// reason to forget what the job was.
func silent(p Projection, s Session) bool {
	return s.PlayMethod != methodDirectPlay && s.Transcode == nil && p.PlayMethod == s.PlayMethod &&
		p.MediaSourceID == s.MediaSourceID && sameSelection(p.Audio, s.AudioIndex) && sameSelection(p.Subtitle, s.SubtitleIndex)
}

func sameSelection(t *Selected, index *int) bool {
	switch {
	case t == nil || index == nil:
		return t == nil && index == nil
	case t.Source == nil:
		return t.Decision == NoStream && *index < 0
	}
	return t.Source.Index == *index
}

// stream brings p's segment, gauges and channel up to what s shows.
func (a *application) stream(p *Instance, s Session) {
	next := project(s)
	p.Live = liveChannel(p.Class, *s.Item)
	if silent(p.Segment.Projection, s) {
		p.Now.Position = s.Position
		return
	}
	p.Now = gauges(s, next)
	if fields := differences(p.Segment.Projection, next); len(fields) > 0 {
		a.restream(p, next, cause(fields), fields, decisionChanged(fields))
	}
}

// restream ends p's segment and starts the next.
func (a *application) restream(p *Instance, next Projection, why ChangeCause, fields []FieldChange, announce bool) {
	previous := p.Segment
	p.Segment = Segment{Ordinal: previous.Ordinal + 1, From: a.now, Projection: next}
	a.events = append(a.events, Event{Kind: Restreamed, Play: *p, Change: &StreamChange{
		At: a.now, Position: p.Now.Position, Cause: why, Fields: fields, Previous: previous, DecisionChanged: announce,
	}})
}
