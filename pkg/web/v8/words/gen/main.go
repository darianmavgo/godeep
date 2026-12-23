// Command gen packs the word lists of an ICU source tree, as Chromium has it,
// into data.bin.
package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func main() {
	icu := flag.String("icu", "", "Chromium's third_party/icu")
	out := flag.String("o", "data.bin", "")
	flag.Parse()
	var head, body []byte
	for _, name := range []string{"cjdict", "thaidict", "laodict", "khmerdict", "burmesedict"} {
		b, err := os.ReadFile(filepath.Join(*icu, "source/data/brkitr/dictionaries", name+".txt"))
		if err != nil {
			log.Fatal(err)
		}
		cost := map[string]int{}
		var l []string
		for _, line := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
			if i := strings.IndexByte(line, '#'); i >= 0 {
				line = line[:i]
			}
			f := strings.Fields(line)
			if len(f) == 0 {
				continue
			}
			if _, ok := cost[f[0]]; !ok {
				l = append(l, f[0])
			}
			cost[f[0]] = 0
			if len(f) > 1 {
				n, err := strconv.Atoi(f[1])
				if err != nil || n > 255 {
					log.Fatalf("%s: %q", name, line)
				}
				cost[f[0]] = n
			}
		}
		slices.Sort(l)
		var z bytes.Buffer
		w, _ := flate.NewWriter(&z, 9)
		var words, costs []byte
		last := ""
		for _, s := range l {
			// What the word shares with the one before, what is new, its cost.
			n := 0
			for n < len(s) && n < len(last) && s[n] == last[n] {
				n++
			}
			words = append(append(words, byte(n), byte(len(s)-n)), s[n:]...)
			costs = append(costs, byte(cost[s]))
			last = s
		}
		w.Write(words)
		w.Write(costs)
		w.Close()
		head = binary.LittleEndian.AppendUint32(head, uint32(len(l)))
		head = binary.LittleEndian.AppendUint32(head, uint32(z.Len()))
		body = append(body, z.Bytes()...)
		fmt.Println(name, len(l), "words,", z.Len(), "bytes")
	}
	if err := os.WriteFile(*out, append(head, body...), 0o644); err != nil {
		log.Fatal(err)
	}
}
