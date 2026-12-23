// Command gen writes ../unicode.dat, the Unicode data that \p{...} needs and
// Go's unicode package lacks, from ICU's ppucd.txt and emoji sequence files:
//
//	go run ./pkg/web/v8/regexp/gen .../third_party/icu/source/data/unidata
package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The binary properties of ECMAScript that are not computed from others.
const wanted = "AHex Alpha Bidi_C Bidi_M CI Cased CWCF CWCM CWKCF CWL CWT CWU Dash DI Dep Dia Emoji EComp EMod EBase EPres ExtPict Ext " +
	"Gr_Base Gr_Ext Hex IDSB IDST IDC IDS Ideo Join_C LOE Lower Math NChar Pat_Syn Pat_WS QMark Radical RI STerm SD Term UIdeo Upper VS WSpace XIDC XIDS"

func ranges(l []bool) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(l); i++ {
		if !l[i] {
			continue
		}
		j := i
		for j+1 < len(l) && l[j+1] {
			j++
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.FormatInt(int64(i-last), 36))
		if j > i {
			b.WriteString("," + strconv.FormatInt(int64(j-i), 36))
		}
		last = j
		i = j
	}
	return b.String()
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gen DIR")
	}
	dir := os.Args[1]
	f, err := os.Open(filepath.Join(dir, "ppucd.txt"))
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	bin := map[string][]bool{}
	for _, n := range strings.Fields(wanted) {
		bin[n] = make([]bool, 0x110000)
	}
	long := map[string]string{}
	scx := map[string][]bool{}
	var scNames, gcNames [][]string
	block := map[string]string{}
	parse := func(base map[string]string, fields []string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for _, x := range fields {
			if x[0] == '-' {
				delete(m, x[1:])
				continue
			}
			k, v, _ := strings.Cut(x, "=")
			m[k] = v
		}
		return m
	}
	version := ""
	set := func(rng string, m map[string]string) {
		a, b, ok := strings.Cut(rng, "..")
		if !ok {
			b = a
		}
		lo, _ := strconv.ParseInt(a, 16, 32)
		hi, _ := strconv.ParseInt(b, 16, 32)
		l := strings.Fields(m["scx"])
		if (len(l) == 0 || l[0] == "<script>") && m["sc"] != "" {
			l = []string{m["sc"]}
		}
		for c := lo; c <= hi; c++ {
			for k, t := range bin {
				_, t[c] = m[k]
			}
			for _, t := range scx {
				t[c] = false
			}
			for _, s := range l {
				if scx[s] == nil {
					scx[s] = make([]bool, 0x110000)
				}
				scx[s][c] = true
			}
		}
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ";")
		switch p[0] {
		case "ucd":
			version = p[1]
		case "property":
			if bin[p[2]] != nil {
				long[p[2]] = p[3]
			}
		case "value":
			if p[1] == "sc" {
				scNames = append(scNames, p[2:])
			} else if p[1] == "gc" {
				gcNames = append(gcNames, p[2:])
			}
		case "block":
			// Its properties are those of all its code points, but for what
			// the lines after it say.
			block = parse(nil, p[2:])
			set(p[1], block)
		case "cp":
			set(p[1], parse(block, p[2:]))
		case "unassigned":
			set(p[1], parse(nil, p[2:]))
		}
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	out, err := os.Create("unicode.dat")
	if err != nil {
		log.Fatal(err)
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "V\t%s\n", version)
	names := strings.Fields(wanted)
	sort.Strings(names)
	for _, n := range names {
		if long[n] == "" {
			log.Fatalf("no property %s", n)
		}
		fmt.Fprintf(w, "P\t%s\t%s\t%s\n", n, long[n], ranges(bin[n]))
	}
	for _, n := range gcNames {
		fmt.Fprintf(w, "G\t%s\n", strings.Join(n, "\t"))
	}
	for _, n := range scNames {
		if scx[n[0]] != nil {
			fmt.Fprintf(w, "S\t%s\t%s\n", strings.Join(n, " "), ranges(scx[n[0]]))
		}
	}
	seqs := map[string][]string{}
	for _, file := range []string{"emoji-sequences.txt", "emoji-zwj-sequences.txt"} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			log.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			p := strings.Split(line, ";")
			if len(p) < 2 {
				continue
			}
			cps, typ := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
			if a, b, ok := strings.Cut(cps, ".."); ok {
				lo, _ := strconv.ParseInt(a, 16, 32)
				hi, _ := strconv.ParseInt(b, 16, 32)
				for c := lo; c <= hi; c++ {
					seqs[typ] = append(seqs[typ], string(rune(c)))
				}
				continue
			}
			s := ""
			for _, h := range strings.Fields(cps) {
				c, _ := strconv.ParseInt(h, 16, 32)
				s += string(rune(c))
			}
			seqs[typ] = append(seqs[typ], s)
		}
	}
	var types []string
	for t := range seqs {
		types = append(types, t)
	}
	sort.Strings(types)
	for _, t := range types {
		fmt.Fprintf(w, "E\t%s\t%s\n", t, strings.Join(seqs[t], " "))
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
