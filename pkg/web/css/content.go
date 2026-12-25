package css

import (
	"slices"
	"strconv"
	"strings"
)

// ContentPart is a part of what ::before, ::after and ::marker say.
type ContentPart struct {
	Kind ContentKind
	Text string // the string, or the name of the counter or the attribute
	Sep  string // between the numbers of counters()
	List string // how a number is written, as in list-style-type
}

type ContentKind uint8

const (
	ContentText ContentKind = iota
	ContentAttr
	ContentCounter  // the innermost counter of the name
	ContentCounters // all of them, from the outermost on
	ContentImage    // the next of Style.ContentPics; Text is how the value names it
	ContentOpenQuote
	ContentCloseQuote
	ContentNoOpenQuote
	ContentNoCloseQuote
)

// CounterOp is what an element does to a counter.
type CounterOp struct {
	Name  string
	Value int
}

// Counters are in the order in which they are done.
type Counters struct {
	Reset, Add, Set []CounterOp
}

func (c *Counters) equal(d *Counters) bool {
	if c == nil || d == nil {
		return c == d
	}
	return c == d || slices.Equal(c.Reset, d.Reset) && slices.Equal(c.Add, d.Add) && slices.Equal(c.Set, d.Set)
}

// counterOps reads "a 2 b". value is for a name without a number.
func counterOps(s string, value int) []CounterOp {
	var out []CounterOp
	for _, f := range strings.Fields(s) {
		if n, err := strconv.Atoi(f); err == nil {
			if len(out) > 0 {
				out[len(out)-1].Value = n
			}
			continue
		}
		if strings.EqualFold(f, "none") {
			return nil
		}
		out = append(out, CounterOp{f, value})
	}
	return out
}

// cssString cuts the string that s begins with from it.
func cssString(s string) (text, rest string, ok bool) {
	if s == "" || s[0] != '"' && s[0] != '\'' {
		return "", s, false
	}
	end := 1
	for end < len(s) && s[end] != s[0] {
		if s[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(s) {
		return "", s, false
	}
	return unescape(s[1:end]), s[end+1:], true
}

// contentParts reads a content property. It reports false if there is
// anything in it that isn't known, except for alternative text after a slash.
func contentParts(s string) ([]ContentPart, bool) {
	var out []ContentPart
	for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
		if s[0] == '/' && len(out) > 0 {
			break
		}
		if text, rest, ok := cssString(s); ok {
			s = rest
			if n := len(out); n > 0 && out[n-1].Kind == ContentText {
				out[n-1].Text += text
			} else {
				out = append(out, ContentPart{Text: text})
			}
			continue
		}
		end := strings.IndexAny(s, " \t\r\n/(\"'")
		if end < 0 {
			end = len(s)
		}
		word := strings.ToLower(s[:end])
		if end == len(s) || s[end] != '(' {
			p := ContentPart{}
			switch word {
			case "open-quote":
				p.Kind = ContentOpenQuote
			case "close-quote":
				p.Kind = ContentCloseQuote
			case "no-open-quote":
				p.Kind = ContentNoOpenQuote
			case "no-close-quote":
				p.Kind = ContentNoCloseQuote
			default:
				return nil, false
			}
			out, s = append(out, p), s[end:]
			continue
		}
		if word == "url" || word == "image-set" || word == "-webkit-image-set" || strings.HasSuffix(word, "-gradient") {
			n := closing(s[end+1:])
			if n < 0 {
				return nil, false
			}
			n += end + 2
			out, s = append(out, ContentPart{Kind: ContentImage, Text: s[:n]}), s[n:]
			continue
		}
		var args []string
		s = strings.TrimSpace(s[end+1:])
		for {
			arg, rest, ok := cssString(s)
			if !ok {
				i := strings.IndexAny(s, ",)")
				if i < 0 {
					return nil, false
				}
				arg, rest = strings.TrimSpace(s[:i]), s[i:]
			}
			args = append(args, arg)
			rest = strings.TrimSpace(rest)
			if rest == "" || rest[0] != ',' && rest[0] != ')' {
				return nil, false
			}
			s = strings.TrimSpace(rest[1:])
			if rest[0] == ')' {
				break
			}
		}
		p := ContentPart{Text: args[0], List: "decimal"}
		style := 1
		switch word {
		case "attr":
			name, _, _ := strings.Cut(args[0], " ")
			p = ContentPart{Kind: ContentAttr, Text: strings.ToLower(name)}
			style = len(args)
		case "counter":
			p.Kind = ContentCounter
		case "counters":
			if len(args) < 2 {
				return nil, false
			}
			p.Kind, p.Sep, style = ContentCounters, args[1], 2
		default:
			return nil, false
		}
		if style < len(args) {
			p.List = numeralName(args[style])
		}
		out = append(out, p)
	}
	return out, len(out) > 0
}

// quoteMarks reads the quotes property: pairs, from the outermost on. It is
// nil for auto.
func quoteMarks(s string) []string {
	if strings.EqualFold(strings.TrimSpace(s), "none") {
		return []string{"", ""}
	}
	var out []string
	for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
		text, rest, ok := cssString(s)
		if !ok {
			return nil
		}
		out, s = append(out, text), rest
	}
	return out[:len(out)&^1]
}

// contentValue writes parts as the content property.
func contentValue(parts []ContentPart, attr func(string) string) string {
	var out []string
	for _, p := range parts {
		list := ""
		if p.List != "decimal" {
			list = ", " + p.List
		}
		switch p.Kind {
		case ContentText:
			out = append(out, inQuotes(p.Text))
		case ContentAttr:
			if attr != nil {
				out = append(out, inQuotes(attr(p.Text)))
			} else {
				out = append(out, "attr("+p.Text+")")
			}
		case ContentCounter:
			out = append(out, "counter("+p.Text+list+")")
		case ContentCounters:
			out = append(out, "counters("+p.Text+", "+inQuotes(p.Sep)+list+")")
		case ContentImage:
			out = append(out, p.Text)
		case ContentOpenQuote:
			out = append(out, "open-quote")
		case ContentCloseQuote:
			out = append(out, "close-quote")
		case ContentNoOpenQuote:
			out = append(out, "no-open-quote")
		case ContentNoCloseQuote:
			out = append(out, "no-close-quote")
		}
	}
	return strings.Join(out, " ")
}

// contentPics gives the pictures that parts name, and has the parts name them as a
// computed value does.
func (st *Style) contentPics(parts []ContentPart, on *Screen) []BGLayer {
	var out []BGLayer
	for i := range parts {
		if parts[i].Kind != ContentImage {
			continue
		}
		pic := imageLayers(parts[i].Text, st.UsedDarkScheme, on)
		if len(pic) != 1 {
			pic = make([]BGLayer, 1)
		} else {
			parts[i].Text = picturesText(pic, st)
		}
		out = append(out, pic[0])
	}
	return out
}

// Stands is the picture that an element with this style shows in place of what is
// in it: its content is one picture. It is nil if there is none.
func (st *Style) Stands() *BGLayer {
	if len(st.ContentParts) != 1 || st.ContentParts[0].Kind != ContentImage {
		return nil
	}
	return &st.ContentPics[0]
}
