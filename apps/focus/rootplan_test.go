package focus

import (
	"strings"
	"testing"
	"time"
)

func TestCheckAddrs(t *testing.T) {
	got, err := CheckAddrs([]string{"172.66.0.227", "2606:4700::6812:1", "172.66.0.227", "::ffff:104.16.1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "104.16.1.1,172.66.0.227,2606:4700::6812:1" {
		t.Fatalf("got %v", got)
	}
	for _, bad := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "100.64.0.1", "169.254.1.1", "0.1.2.3", "224.0.0.1",
		"::1", "::", "fe80::1", "fec0::1", "fd00::1", "ff02::1", "x.com", "1.2.3.0/24", ""} {
		if _, err := CheckAddrs([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := CheckAddrs(make([]string, MaxRootAddrs+1)); err == nil {
		t.Error("too many accepted")
	}
}

const baseHosts = "127.0.0.1 localhost\n::1 localhost\n# mine\n10.0.0.5 nas\n"

func TestHostsRefusal(t *testing.T) {
	blocked := RewriteHostsFor("darwin", baseHosts, []string{"x.com", "www.x.com"})
	if why := HostsRefusal(baseHosts, blocked); why != "" {
		t.Fatalf("godeep's own rewrite refused: %s\n%s", why, blocked)
	}
	if why := HostsRefusal(blocked, baseHosts); why != "" {
		t.Fatalf("clearing refused: %s", why)
	}
	for name, proposed := range map[string]string{
		"outside":   strings.Replace(blocked, "10.0.0.5 nas", "6.6.6.6 nas", 1),
		"redirect":  strings.Replace(blocked, "127.0.0.1 x.com", "6.6.6.6 x.com", 1),
		"localhost": baseHosts + MarkBegin + "\n0.0.0.0 localhost\n" + MarkEnd + "\n",
		"unclosed":  baseHosts + MarkBegin + "\n0.0.0.0 x.com\n",
		"two":       blocked + MarkBegin + "\n" + MarkEnd + "\n",
		"extra":     baseHosts + MarkBegin + "\n0.0.0.0 x.com y.com\n" + MarkEnd + "\n",
	} {
		if HostsRefusal(baseHosts, proposed) == "" {
			t.Errorf("%s: accepted\n%s", name, proposed)
		}
	}
}

func TestCheckRootPlan(t *testing.T) {
	now := time.Now()
	blocked := RewriteHostsFor("darwin", baseHosts, []string{"x.com"})
	p := RootPlan{Hosts: &blocked, Cleared: baseHosts, Addrs: []string{"1.1.1.1"}, EndsAt: now.Add(time.Hour)}
	if _, err := CheckRootPlan(p, baseHosts, now); err != nil {
		t.Fatal(err)
	}
	p.EndsAt = now.Add(-time.Second)
	if _, err := CheckRootPlan(p, baseHosts, now); err == nil {
		t.Fatal("an ended block was accepted")
	}
	clear := baseHosts
	end := RootPlan{Hosts: &clear, Cleared: baseHosts}
	if _, err := CheckRootPlan(end, blocked, now); err != nil || end.Blocking() {
		t.Fatalf("ending: %v blocking=%v", err, end.Blocking())
	}
	evil := "6.6.6.6 bank.com\n"
	if _, err := CheckRootPlan(RootPlan{Cleared: evil}, baseHosts, now); err == nil {
		t.Fatal("a cleared text rewriting the file was accepted")
	}
}

func TestFirewallChunks(t *testing.T) {
	var addrs []string
	for i := 0; i < 5; i++ {
		addrs = append(addrs, "1.1.1."+string(rune('1'+i)))
	}
	addrs = append(addrs, "2606:4700::1")
	chunks, fams := FirewallChunks(addrs, 2)
	if len(chunks) != 4 || fams[0] != "IPv4" || fams[3] != "IPv6" || len(chunks[2]) != 1 {
		t.Fatalf("%v %v", chunks, fams)
	}
}
