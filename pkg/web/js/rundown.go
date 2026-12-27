package js

import (
	"fmt"
	"hash/crc32"
	"net/url"
	"strconv"
	"unicode/utf8"

	"godeep/pkg/web/trace"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// The scripts of a page in a recording, with their text: what the insights about the
// JavaScript of a page look at, and what a saved recording has of its sources
// (Script::TraceScriptRundown).

const (
	sourceMost  = 25_000_000 // the longest script whose text is recorded
	sourcePart  = 1_000_000  // the most of it in one event
	sourceMapAt = 2048       // the longest address of a source map
)

// isolateName tells the engines of a recording apart. Here each frame has one.
func (r *Runtime) isolateName() string {
	at := ""
	if rec := r.Trace.On(); rec != nil {
		at = r.Trace.Frame(rec)
	}
	return strconv.FormatUint(uint64(r.Trace.Process)<<32|uint64(crc32.ChecksumIEEE([]byte(at))), 10)
}

// rundown records what s is and what it says.
func (r *Runtime) rundown(rec *trace.Recorder, s *v8.Script) {
	name := r.isolateName()
	if rec.Wants(trace.Scripts) {
		at, plan := s.Magic("sourceURL"), s.Magic("sourceMappingURL")
		data := trace.Args{"scriptId": s.ID, "executionContextId": 1, "isolate": name, "isModule": s.Module, "hasSourceUrl": at != ""}
		if at != "" {
			data["sourceUrl"] = at
		}
		if len(plan) > sourceMapAt {
			data["sourceMapUrlElided"] = true
		} else if plan != "" {
			data["sourceMapUrl"] = plan
		}
		if !s.FromEval {
			data["url"] = r.AddressOf(s)
		}
		r.Trace.Now(rec, "ScriptCatchup", trace.Scripts, trace.Args{"data": data})
	}
	if !rec.Wants(trace.Sources) {
		return
	}
	size := value.UTF16Len(s.Text)
	// Moments, as the tools put the longest of what begins together first, which would mix the parts.
	add := func(what string, data trace.Args) {
		data["isolate"], data["scriptId"] = name, s.ID
		r.Trace.Now(rec, what, trace.Sources, trace.Args{"data": data})
	}
	switch {
	case size > sourceMost:
		add("TooLargeScriptCatchup", trace.Args{"length": size, "limit": sourceMost})
	case size <= sourcePart:
		add("ScriptCatchup", trace.Args{"length": size, "sourceText": s.Text})
	default:
		n := size/sourcePart + 1
		for i, rest := 0, s.Text; i < n; i++ {
			to := units(rest, sourcePart)
			add("LargeScriptCatchup", trace.Args{"splitIndex": i, "splitCount": n, "sourceText": rest[:to]})
			rest = rest[to:]
		}
	}
}

// units is how many bytes of s are its first n UTF-16 units, or one less so that no
// character is cut.
func units(s string, n int) int {
	at := 0
	for at < len(s) && n > 0 {
		c, size := utf8.DecodeRuneInString(s[at:])
		if n--; c > 0xffff {
			if n--; n < 0 {
				break
			}
		}
		at += size
	}
	return at
}

// scriptCompiled records which frame s is of, if the page runs it and not a script.
func (r *Runtime) scriptCompiled(rec *trace.Recorder, s *v8.Script) {
	if s.FromEval || !rec.Wants(trace.Targets) {
		return
	}
	name, kind, origin := "ScriptCompiled", "page", ""
	if s.Module {
		name = "ModuleEvaluated"
	}
	if !r.Trace.Outermost() {
		kind = "iframe"
	}
	if u, err := url.Parse(r.DocumentURL); err == nil && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	r.Trace.Now(rec, name, trace.Targets, r.Trace.Data(rec, trace.Args{"scriptId": s.ID, "isolate": r.isolateName(), "url": r.DocumentURL, "origin": origin,
		"contextType": "default", "isDefault": true, "frameType": kind, "v8context": fmt.Sprintf("%032X", r.isolateName())}))
}
