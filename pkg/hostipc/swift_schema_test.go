package hostipc_test

import (
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"godeep/pkg/hostipc"
)

// The Swift codec keeps its own copy of hostipc.proto (mac-app Proto.swift)
// and of the method table (also in linux-app pbjson.cpp). These must not drift.

func TestSwiftSchemaMatchesProto(t *testing.T) {
	protoSrc, err := os.ReadFile("hostipc.proto")
	if err != nil {
		t.Fatal(err)
	}
	swift, err := os.ReadFile("../../mac-app/Sources/GoDeepKit/Proto.swift")
	if err != nil {
		t.Fatal(err)
	}
	got := schemaFields(t, string(swift))
	want := protoFields(t, string(protoSrc))
	if len(got) != len(want) {
		t.Fatalf("schema has %d messages, proto has %d", len(got), len(want))
	}
	for name, fields := range want {
		have, ok := got[name]
		if !ok {
			t.Errorf("proto message %s missing from Proto.swift", name)
			continue
		}
		if strings.Join(have, " ") != strings.Join(fields, " ") {
			t.Errorf("%s\n  proto %s\n  swift %s", name, strings.Join(fields, " "), strings.Join(have, " "))
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("Proto.swift message %s is not in hostipc.proto", name)
		}
	}
}

func TestSwiftMethodsMatchKernelAndQt(t *testing.T) {
	swift, err := os.ReadFile("../../mac-app/Sources/GoDeepKit/Proto.swift")
	if err != nil {
		t.Fatal(err)
	}
	qt, err := os.ReadFile("../../linux-app/src/pbjson.cpp")
	if err != nil {
		t.Fatal(err)
	}
	kernel, err := os.ReadFile("../../kernel/hostipc.go")
	if err != nil {
		t.Fatal(err)
	}
	csharp, err := os.ReadFile("../../windows-app/src/GoDeep.UI/Ipc/PbCodec.cs")
	if err != nil {
		t.Fatal(err)
	}
	sm := methodBlock(t, string(swift))
	qm := qtMethods(t, string(qt))
	cm := methodBlock(t, string(csharp))
	if len(sm) != len(qm) || len(sm) != len(cm) {
		t.Fatalf("methods swift %d qt %d csharp %d", len(sm), len(qm), len(cm))
	}
	for name, spec := range qm {
		if sm[name] != spec {
			t.Errorf("%s: qt %q swift %q", name, spec, sm[name])
		}
		if cm[name] != spec {
			t.Errorf("%s: qt %q csharp %q", name, spec, cm[name])
		}
	}
	km := kernelMethods(t, string(kernel))
	if len(km) != len(sm) {
		t.Fatalf("kernel methods %d, swift methods %d\nkernel %#v", len(km), len(sm), km)
	}
	for _, name := range km {
		if _, ok := sm[name]; !ok {
			t.Errorf("kernel method %s missing from Proto.swift", name)
		}
	}
}

func TestSwiftGoldenBytes(t *testing.T) {
	execParams, err := proto.Marshal(&hostipc.ExecParams{Cmd: "ps"})
	if err != nil {
		t.Fatal(err)
	}
	execReq, err := proto.Marshal(&hostipc.RequestHeader{Method: "exec.run", Params: execParams})
	if err != nil {
		t.Fatal(err)
	}
	ping, err := proto.Marshal(&hostipc.RequestHeader{Method: "daemon.ping"})
	if err != nil {
		t.Fatal(err)
	}
	complete, err := proto.Marshal(&hostipc.CompleteResult{Start: 3, Candidates: []string{"ls", "lsdev"}})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := proto.Marshal(&hostipc.SQLQueryResult{
		Columns:  []string{"one", "two"},
		Rows:     []*hostipc.StringRow{{Cells: []string{"1", "two"}}},
		RowCount: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	// These are the byte strings GoDeepChecks encodes and decodes by hand.
	checkHex(t, "exec.run", execReq, "0a08657865632e72756e12040a027073")
	checkHex(t, "daemon.ping", ping, "0a0b6461656d6f6e2e70696e67")
	checkHex(t, "complete", complete, "080312026c7312056c73646576")
	checkHex(t, "sql", sql, "0a036f6e650a0374776f12080a01310a0374776f1801")
}

func checkHex(t *testing.T, what string, b []byte, want string) {
	t.Helper()
	got := hex.EncodeToString(b)
	if got != want {
		t.Errorf("%s bytes %s, want %s", what, got, want)
	}
}

func schemaFields(t *testing.T, swift string) map[string][]string {
	t.Helper()
	block := between(t, swift, "SCHEMA-BEGIN", "SCHEMA-END")
	out := map[string][]string{}
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		f := strings.Split(line, " ")
		out[f[0]] = f[1:]
	}
	return out
}

func protoFields(t *testing.T, src string) map[string][]string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^message (\w+) \{([^}]*)\}`)
	fieldRe := regexp.MustCompile(`(?m)^\s*(?:(optional|repeated)\s+)?(.+?)\s+(\w+)\s*=\s*(\d+)\s*;`)
	out := map[string][]string{}
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		var fields []string
		for _, f := range fieldRe.FindAllStringSubmatch(m[2], -1) {
			fields = append(fields, protoToken(f[1], strings.TrimSpace(f[2]), f[3], f[4]))
		}
		if len(fields) == 0 {
			t.Errorf("message %s parsed no fields", m[1])
		}
		out[m[1]] = fields
	}
	return out
}

func protoToken(qual, typ, name, num string) string {
	kind := ""
	switch typ {
	case "bool":
		kind = "b"
	case "int32":
		kind = "i32"
	case "int64":
		kind = "i64"
	case "uint64":
		kind = "u64"
	case "double":
		kind = "f64"
	case "string":
		kind = "s"
	case "bytes":
		kind = "y"
	default:
		if strings.HasPrefix(typ, "map<") {
			kind = "map"
		} else {
			kind = "m:" + typ
		}
	}
	if qual == "repeated" {
		kind = "*" + kind
	}
	if qual == "optional" {
		kind = "?" + kind
	}
	return name + ":" + kind + ":" + num
}

func methodBlock(t *testing.T, swift string) map[string]string {
	t.Helper()
	block := between(t, swift, "METHOD-BEGIN", "METHOD-END")
	out := map[string]string{}
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		p := strings.Split(line, "|")
		if len(p) != 4 {
			t.Fatalf("method line %q", line)
		}
		out[p[0]] = line
	}
	return out
}

func qtMethods(t *testing.T, src string) map[string]string {
	t.Helper()
	re := regexp.MustCompile(`\{"([a-z0-9.]+)", \{([^}]*)\}\}`)
	out := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		parts := strings.Split(m[2], ",")
		if len(parts) != 3 {
			t.Fatalf("qt method %s: %q", m[1], m[2])
		}
		var p [3]string
		for i, part := range parts {
			part = strings.TrimSpace(part)
			if part == "nullptr" {
				continue
			}
			p[i] = strings.Trim(part, `"`)
		}
		out[m[1]] = m[1] + "|" + p[0] + "|" + p[1] + "|" + p[2]
	}
	if len(out) == 0 {
		t.Fatal("no methods in pbjson.cpp")
	}
	return out
}

func kernelMethods(t *testing.T, src string) []string {
	t.Helper()
	i := strings.Index(src, "func (s *hostIPCService) handle(")
	if i < 0 {
		t.Fatal("handle not found")
	}
	rest := src[i:]
	j := strings.Index(rest, "\nfunc ")
	if j < 0 {
		t.Fatal("handle end not found")
	}
	body := rest[:j]
	re := regexp.MustCompile(`case "([a-z0-9.]+)":`)
	var names []string
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		names = append(names, m[1])
	}
	return names
}

func between(t *testing.T, s, start, end string) string {
	t.Helper()
	i := strings.Index(s, start)
	j := strings.Index(s, end)
	if i < 0 || j < 0 || j < i {
		t.Fatalf("markers %s %s", start, end)
	}
	return s[i+len(start) : j]
}
