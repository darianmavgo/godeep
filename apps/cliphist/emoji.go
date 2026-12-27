package cliphist

import "strings"

// Emoji represents one entry in the built-in UTF-8 emoji picker catalog.
type Emoji struct {
	Char     string
	Name     string
	Category string
	Keywords string
}

var emojiCategories = []string{
	"All",
	"Smileys",
	"Gestures",
	"Nature",
	"Objects",
	"Symbols",
	"Arrows",
}

// EmojiCategories returns the ordered list of emoji picker categories.
func EmojiCategories() []string {
	out := make([]string, len(emojiCategories))
	copy(out, emojiCategories)
	return out
}

var emojiCatalog = []Emoji{
	// Smileys
	{"😀", "grinning", "Smileys", "happy smile face"},
	{"😂", "joy", "Smileys", "laugh tears funny lol"},
	{"😊", "blush", "Smileys", "smile warm happy"},
	{"😎", "sunglasses", "Smileys", "cool shades"},
	{"🤔", "thinking", "Smileys", "hmm wonder ponder"},
	{"🥳", "party", "Smileys", "celebrate birthday hooray"},
	{"😴", "sleeping", "Smileys", "tired zzz nap"},
	{"🤯", "mindblown", "Smileys", "shocked amazed"},
	{"😅", "sweat smile", "Smileys", "phew relief nervous"},
	{"❤️", "red heart", "Smileys", "love like"},

	// Gestures
	{"👍", "thumbs up", "Gestures", "yes ok approve good"},
	{"👎", "thumbs down", "Gestures", "no bad reject"},
	{"👋", "wave", "Gestures", "hello hi bye"},
	{"🙌", "raised hands", "Gestures", "hooray praise celebrate"},
	{"👏", "clap", "Gestures", "applause bravo"},
	{"🤝", "handshake", "Gestures", "deal agree partner"},
	{"🙏", "folded hands", "Gestures", "please thanks pray"},
	{"💪", "flexed biceps", "Gestures", "strong power muscle"},
	{"✌️", "victory", "Gestures", "peace two"},
	{"👀", "eyes", "Gestures", "look watch see"},

	// Nature
	{"🔥", "fire", "Nature", "hot lit flame"},
	{"✨", "sparkles", "Nature", "magic shine stars"},
	{"🌟", "glowing star", "Nature", "star bright"},
	{"☀️", "sun", "Nature", "sunny bright weather"},
	{"🌧️", "rain", "Nature", "cloud weather storm"},
	{"⚡", "lightning", "Nature", "bolt fast electric zap"},
	{"🌊", "wave", "Nature", "ocean water sea"},
	{"🌲", "evergreen", "Nature", "tree forest pine"},
	{"🚀", "rocket", "Nature", "launch ship fast space"},
	{"🌍", "earth", "Nature", "globe world planet"},

	// Objects
	{"💻", "laptop", "Objects", "computer code dev mac"},
	{"⌨️", "keyboard", "Objects", "type input"},
	{"🖥️", "desktop", "Objects", "monitor screen display"},
	{"📋", "clipboard", "Objects", "copy paste notes"},
	{"📝", "memo", "Objects", "note write edit"},
	{"📁", "folder", "Objects", "directory files"},
	{"🔍", "magnifying glass", "Objects", "search find grep"},
	{"🔧", "wrench", "Objects", "tool fix config"},
	{"🔒", "lock", "Objects", "secure private password"},
	{"📦", "package", "Objects", "box build release"},

	// Symbols
	{"✅", "check mark", "Symbols", "done pass ok yes"},
	{"❌", "cross mark", "Symbols", "no fail error cancel"},
	{"⚠️", "warning", "Symbols", "alert caution"},
	{"ℹ️", "info", "Symbols", "information help"},
	{"❓", "question", "Symbols", "ask help"},
	{"❗", "exclamation", "Symbols", "important alert"},
	{"➕", "plus", "Symbols", "add new"},
	{"➖", "minus", "Symbols", "remove subtract"},
	{"📌", "pushpin", "Symbols", "pin save keep"},
	{"⭐", "star", "Symbols", "favorite bookmark"},

	// Arrows
	{"⬆️", "up arrow", "Arrows", "north top"},
	{"⬇️", "down arrow", "Arrows", "south bottom"},
	{"⬅️", "left arrow", "Arrows", "west back prev"},
	{"➡️", "right arrow", "Arrows", "east next forward"},
	{"↗️", "up-right arrow", "Arrows", "northeast link"},
	{"↘️", "down-right arrow", "Arrows", "southeast"},
	{"🔄", "refresh", "Arrows", "reload sync loop"},
	{"↩️", "return arrow", "Arrows", "undo back enter"},
	{"↪️", "forward arrow", "Arrows", "redo"},
	{"🔀", "shuffle", "Arrows", "random mix"},
}

// SearchEmoji filters the built-in emoji catalog by category (empty or "All"
// matches every category) and case-insensitive query against char, name,
// category, and keywords.
func SearchEmoji(query, category string) []Emoji {
	q := strings.ToLower(strings.TrimSpace(query))
	cat := strings.TrimSpace(category)
	if strings.EqualFold(cat, "all") {
		cat = ""
	}
	var out []Emoji
	for _, e := range emojiCatalog {
		if cat != "" && !strings.EqualFold(e.Category, cat) {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(e.Name), q) &&
				!strings.Contains(strings.ToLower(e.Keywords), q) &&
				!strings.Contains(strings.ToLower(e.Category), q) &&
				!strings.Contains(e.Char, q) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}
