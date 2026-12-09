package settings

import "strings"

var dateFormatReplacer = strings.NewReplacer(
	"yyyy", "2006",
	"yy", "06",
	"MMMM", "January",
	"MMM", "Jan",
	"MM", "01",
	"dddd", "Monday",
	"ddd", "Mon",
	"dd", "02",
	"HH", "15",
	"hh", "03",
	"mm", "04",
	"ss", "05",
	"tt", "PM",
	"aa", "PM",
)

// FormatTimeLayout converts a user-facing date/time format pattern (such as
// "yyyy-MM-dd hh:mm") into a Go time.Format layout ("2006-01-02 03:04").
// Existing Go layouts like "Mon 15:04" or "2006-01-02 15:04" pass through
// unchanged. Empty input returns "".
func FormatTimeLayout(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return ""
	}
	return dateFormatReplacer.Replace(pattern)
}
