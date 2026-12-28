package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// report collects the answers. Nothing that identifies the owner, the printer or the
// network may end up in it: it is made to be pasted in public.
type report struct {
	answers  [][2]string
	messages [][2]string
	slots    [][]string
	names    map[string]string // file name without extension → made-up name
}

func newReport() report { return report{names: map[string]string{}} }

func (r *report) answer(question, answer string) {
	r.answers = append(r.answers, [2]string{question, answer})
}

func (r *report) message(title string, data []byte) {
	text := "no answer"
	if data != nil {
		text = r.mask(data)
	}
	r.messages = append(r.messages, [2]string{title, text})
}

const maxList = 5 // longer lists are cut

// Text is only shown in these fields. In all others, also ones we have never heard of,
// only its length is shown.
var shown = map[string]bool{
	"MachineName": true, "BrandName": true, "ProtocolVersion": true, "FirmwareVersion": true, "XYZsize": true, "Resolution": true,
	"CurrenCoord": true, "NetworkStatus": true, "Capabilities": true, "SupportFileType": true,
	"brand": true, "filament_type": true, "filament_name": true, "filament_code": true, "filament_color": true,
}

// Fields with a file name or an address, where the shape is interesting.
var paths = map[string]bool{
	"name": true, "Filename": true, "FileName": true, "TaskName": true, "Thumbnail": true, "TimeLapseVideoUrl": true,
	"Url": true, "VideoUrl": true,
}

func (r *report) mask(data []byte) string {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Sprintf("not JSON, %d bytes", len(data))
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	enc.Encode(r.maskValue("", v)) // decoded JSON can always be encoded
	return strings.TrimSpace(out.String())
}

func (r *report) maskValue(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, child := range v {
			out[k] = r.maskValue(k, child)
		}
		return out
	case []any:
		out := []any{}
		for i, child := range v {
			if i == maxList {
				out = append(out, fmt.Sprintf("<%d more>", len(v)-maxList))
				break
			}
			out = append(out, r.maskValue(key, child))
		}
		return out
	case string:
		switch {
		case v == "":
			return v
		case shown[key]:
			return plain(v)
		case paths[key]:
			return r.maskPath(v)
		case key == "Topic":
			if parts := strings.Split(v, "/"); len(parts) == 3 {
				return parts[0] + "/" + parts[1] + "/<hidden>"
			}
		}
		return fmt.Sprintf("<text, %d characters>", utf8.RuneCountInString(v))
	case json.Number:
		if len(v) > 11 && !strings.Contains(string(v), ".") {
			return fmt.Sprintf("<number, %d digits>", len(v))
		}
	}
	return v
}

var (
	knownFolder = regexp.MustCompile(`^(aic[a-z_-]*|timelapse|thumbnails?)$`)
	knownType   = regexp.MustCompile(`^\.(gcode|3mf|mp4|png|jpg|jpeg|bmp|stl)$`)
)

// maskPath keeps the shape of a path or an address: port, fixed folders and file type.
func (r *report) maskPath(s string) string {
	prefix, rest := "", s
	if scheme, after, ok := strings.Cut(s, "://"); ok {
		prefix, rest = scheme+"://", after
	}
	if prefix != "" || regexp.MustCompile(`^[^/]+:\d+/`).MatchString(rest) || regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+/`).MatchString(rest) {
		host, after, _ := strings.Cut(rest, "/")
		prefix += "<printer>"
		if u, err := url.Parse("http://" + host); err == nil && u.Port() != "" {
			prefix += ":" + u.Port()
		}
		rest = "/" + after
	}
	rest, query, hasQuery := strings.Cut(rest, "?")
	parts := strings.Split(rest, "/")
	own := !strings.HasPrefix(rest, "/") // from here on the owner chose the names
	for i, part := range parts {
		switch {
		case part == "":
		case i == len(parts)-1 && !(i == 1 && (part == "local" || part == "usb")):
			parts[i] = r.madeUp(part)
		case part == "local" || part == "usb":
			own = true
		case own && !knownFolder.MatchString(part):
			parts[i] = "<folder>"
		}
	}
	rest = strings.Join(parts, "/")
	if hasQuery {
		rest += fmt.Sprintf("?<%d characters>", len(query))
	}
	return prefix + rest
}

// madeUp gives a file the same made-up name everywhere, so that messages can be compared.
func (r *report) madeUp(name string) string {
	kind := strings.ToLower(path.Ext(name))
	if !knownType.MatchString(kind) {
		kind = ""
	}
	stem := name[:len(name)-len(kind)]
	if r.names[stem] == "" {
		r.names[stem] = fmt.Sprintf("file-%d", len(r.names)+1)
	}
	return r.names[stem] + kind
}

// plain makes text from the printer harmless in a Markdown table.
func plain(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune("|`<>[]", c) {
			return ' '
		}
		return c
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return strings.TrimSpace(s)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// The last safety net, for anything that got through above.
var identifying = []*regexp.Regexp{
	regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`),
	regexp.MustCompile(`(?i)\b[0-9a-f]{2}([:-][0-9a-f]{2}){5}\b`),
	regexp.MustCompile(`(?i)\b[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`),
	regexp.MustCompile(`(?i)\b[0-9a-f]{12,}\b`),
	regexp.MustCompile(`(?i)\bfe80:[0-9a-f:]+`),
	regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.]+`),
}

func (r *report) render(o Options, id string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("# Centauri Carbon probe\n")
	line("Made %s by centauri-bambu %s on %s. Nothing on the printer was started or changed.", time.Now().Format("2006-01-02 15:04"), o.Version, runtime.GOOS)
	line("Addresses, IDs, the printer's name and file names are hidden. Look through it before you share it.\n")
	if o.BridgeRunning {
		line("The bridge was running and may have had one connection already, so \"second\" below can mean the third.\n")
	}
	line("## Answers\n\n| Question | Answer |\n|---|---|")
	for _, a := range r.answers {
		line("| %s | %s |", a[0], a[1])
	}
	if len(r.slots) > 0 {
		line("\n## CANVAS slots\n\nPlease fill in the last column: what is really in the slot, and its number on the CANVAS.\n")
		line("| Place in the answer | canvas_id | tray_id | Type | Name | Brand | Colour | Really there |\n|---|---|---|---|---|---|---|---|")
		for _, s := range r.slots {
			line("| %s | |", strings.Join(s, " | "))
		}
	}
	line("\n## Still open\n\nThese need a print, a change on the printer or your eyes:\n")
	for _, s := range []string{
		"Which port takes uploads for real, and if the printer accepts a file from Bambu Studio and reads its time and picture.",
		"If the chosen CANVAS slot is the one that is used, also when a file uses only some of its filaments.",
		"If light and temperatures can be changed during a print.",
		"Exporting a time-lapse, and editing, loading and unloading CANVAS filaments.",
		"What the printer's own web page shows: open the printer's address in a browser and take a picture. Hide the address and the printer's name.",
	} {
		line("- %s", s)
	}
	line("\n## Messages\n\nHidden text is shown as its length. Lists are cut after %d entries.", maxList)
	for _, m := range r.messages {
		line("\n### %s\n\n```json\n%s\n```", m[0], m[1])
	}
	text := b.String()
	for _, secret := range []string{o.Host, id} {
		if len(secret) > 3 {
			text = strings.ReplaceAll(text, secret, "<hidden>")
		}
	}
	for _, re := range identifying {
		text = re.ReplaceAllString(text, "<hidden>")
	}
	return text
}
