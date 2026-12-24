package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

//go:embed members.js
var membersJS string

const membersPage = `<!doctype html><meta charset=utf-8><title>members</title><body><script>
var interfaces = LIST;
SCRIPT
</script>`

// memberPages ask of the members of interfaces what they do: what an attribute
// is, what it is after odd values were set, and what a function gives for odd
// arguments. An answer is a value, or an error's name and text.
//
// Which interfaces and members there are, Chromium itself is asked first.
func (c *checker) memberPages() []page {
	list := page{ID: "members-list", HTML: strings.NewReplacer("LIST", "null", "SCRIPT", membersJS).Replace(membersPage), Limit: 40 * time.Second}
	c.s.add([]page{list})
	o := c.chromium([]page{list})[list.ID]
	if o.Broken != "" {
		check(fmt.Errorf("members-list: %s", o.Broken))
	}
	var names []string
	for name := range o.Answers {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []page
	const size = 6
	for i := 0; i < len(names); i += size {
		part := map[string][]string{}
		for _, n := range names[i:min(len(names), i+size)] {
			part[n] = strings.Fields(o.Answers[n])
		}
		b, err := json.Marshal(part)
		check(err)
		out = append(out, page{ID: fmt.Sprintf("members-%03d", i/size), HTML: strings.NewReplacer("LIST", string(b), "SCRIPT", membersJS).Replace(membersPage), Limit: 40 * time.Second})
	}
	return out
}

// commonNames are names that scripts have for things of their own, so that
// seeing one in a site's script says nothing.
var commonNames = map[string]bool{}

func init() {
	for _, n := range strings.Fields("name value type id length get set has add delete clear match matches keys values entries forEach item data text title label start end width height size close open play pause cancel abort result error state status code key x y index parent content src href host path method body url mode target source action order span rules style media lang dir color process update remove replace append item assign load find filter map push pop sort join slice reverse splice concat test exec") {
		commonNames[n] = true
	}
}
