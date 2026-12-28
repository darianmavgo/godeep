package content

import (
	"regexp"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
)

// What Chromium's password manager tells the developers of a page about its
// forms, in the console (page_passwords_analyser.cc).

var (
	notWord   = regexp.MustCompile(`\W`)
	userNames = []*regexp.Regexp{regexp.MustCompile(`^(user(name)?|login)$`), regexp.MustCompile(`^(email(address)?)$`), regexp.MustCompile(`^((mobile)?(telephone)?(number|no))$`)}
)

// passwordNotes looks at the forms and fields that it hasn't seen before.
func (p *Page) passwordNotes() {
	var forms, loose, labels []*dom.Node
	fields := map[*dom.Node][]*dom.Node{}
	ids := map[string]*dom.Node{}
	any := false
	p.Doc.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement {
			return
		}
		if id := n.Get("id"); id != "" && ids[id] == nil {
			ids[id] = n
		}
		any = any || n.Tag == "input" && n.Get("type") == "password"
	})
	if !any {
		return
	}
	p.Doc.Walk(func(n *dom.Node) {
		switch {
		case n.Type != dom.TypeElement:
		case n.Tag == "form":
			forms = append(forms, n)
		case n.Tag == "label":
			labels = append(labels, n)
		case n.Tag == "input" && !p.passwordsSeen.get(n):
			form := ids[n.Get("form")]
			if !n.HasAttr("form") {
				form = above(n, "form")
			}
			kind, has := n.Get("type"), n.HasAttr("type")
			if form != nil && form.Tag == "form" {
				p.passwordsSeen.put(n, true)
				if !has || slices.Contains([]string{"email", "password", "tel", "text"}, kind) {
					fields[form] = append(fields[form], n)
				}
			} else if kind == "password" {
				p.passwordsSeen.put(n, true)
				loose = append(loose, n)
			}
		}
	})
	for _, n := range loose {
		p.passwordNote("Password field is not contained in a form:", n)
	}
	for _, f := range forms {
		p.passwordForm(f, fields[f], labels, ids)
	}
}

func above(n *dom.Node, tag string) *dom.Node {
	for n = n.Parent; n != nil && n.Tag != tag; n = n.Parent {
	}
	return n
}

func (p *Page) passwordForm(form *dom.Node, in, labels []*dom.Node, ids map[string]*dom.Node) {
	var texts, words, sure []int
	changes := 0 // from text to passwords and back
	for i, n := range in {
		password := n.Get("type") == "password"
		if password {
			words = append(words, i)
			if a := n.Get("autocomplete"); a == "current-password" || a == "new-password" {
				sure = append(sure, i)
			}
		} else {
			texts = append(texts, i)
		}
		if password == (changes%2 == 0) {
			changes++
		}
	}
	if len(words) == 0 {
		return
	}
	named := len(sure) > 0 && len(texts) > 0 && texts[0] < sure[0]
	if len(sure) > 0 && !named {
		p.passwordNote("Password forms should have (optionally hidden) username fields for accessibility:", form)
	}
	if changes >= 3 || len(words) > 3 {
		p.passwordNote("Multiple forms should be contained in their own form elements; break up complex forms into ones that represent a single action:", form)
		return
	}
	guess := map[int]string{}
	if named {
		user := 0
		for _, i := range texts {
			if i < sure[0] {
				user = i
			}
		}
		said := []int{-1, -1, -1}
		for _, l := range labels {
			if above(l, "form") != form {
				continue
			}
			of := ids[l.Get("for")]
			if !l.HasAttr("for") {
				of = l.First("input")
			}
			if at := slices.Index(in, of); of != nil && at >= 0 {
				text := notWord.ReplaceAllString(l.TextContent(), "")
				for i, r := range userNames {
					if r.MatchString(text) {
						said[i] = at
					}
				}
			}
		}
		if i := slices.IndexFunc(said, func(at int) bool { return at >= 0 }); i >= 0 {
			user = said[i]
		}
		guess[user] = "username"
	}
	switch n := len(words); n {
	case 3, 2:
		if n == 3 {
			guess[words[0]] = "current-password"
		}
		guess[words[n-2]], guess[words[n-1]] = "new-password", "new-password"
	case 1:
		guess[words[0]] = "new-password"
		if len(texts) > 0 {
			guess[words[0]] = "current-password"
		}
	}
	for i, n := range in {
		if g := guess[i]; g != "" && !n.HasAttr("autocomplete") {
			p.passwordNote(`Input elements should have autocomplete attributes (suggested: "`+g+`"):`, n)
		}
	}
}

func (p *Page) passwordNote(text string, n *dom.Node) {
	text = "[DOM] " + text + " (More info: https://goo.gl/9p2vKq)"
	if n.Get("type") != "password" || nodeValue(n) == "" {
		text += " %o"
	}
	p.AddConsole("debug", text)
}
