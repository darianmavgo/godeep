package bluetooth

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Bond is what pairing leaves: the key that encrypts later connections.
type Bond struct {
	Addr     string `json:"addr"`      // "D9:DB:FC:07:93:16"
	AddrType string `json:"addr_type"` // "public" or "random"
	Name     string `json:"name,omitempty"`
	LTK      string `json:"ltk"` // 16 bytes, hex, least significant first (as sent)
	EDiv     uint16 `json:"ediv"`
	Rand     uint64 `json:"rand"`
	IRK      string `json:"irk,omitempty"`
	SC       bool   `json:"sc"`             // LE Secure Connections
	Auth     bool   `json:"auth,omitempty"` // paired with a passkey or a compared number (MITM-protected)
	From     string `json:"from,omitempty"` // "pairing", "bluez import"
	// BR/EDR (AddrType "bredr")
	LinkKey string `json:"link_key,omitempty"` // 16 bytes, hex, as HCI carries it
	KeyType int    `json:"key_type,omitempty"` // HCI link key type
	HIDDesc string `json:"hid_desc,omitempty"` // the report descriptor (SDP), hex
}

// address parses the bond's address with its type.
func (b *Bond) address() (Addr, error) {
	a, err := ParseAddr(b.Addr)
	if err != nil {
		return Addr{}, err
	}
	a.Random = b.AddrType == "random" || b.AddrType == "static"
	return a, nil
}

func (b *Bond) key() ([16]byte, error) {
	var k [16]byte
	if b.Classic() {
		v, err := hex.DecodeString(b.LinkKey)
		if err != nil || len(v) != 16 {
			return k, fmt.Errorf("bluetooth: bond %s: bad link key", b.Addr)
		}
		copy(k[:], v)
		return k, nil
	}
	v, err := hex.DecodeString(b.LTK)
	if err != nil || len(v) != 16 {
		return k, fmt.Errorf("bluetooth: bond %s: bad key", b.Addr)
	}
	copy(k[:], v)
	return k, nil
}

// BondStore keeps bonds across boots (GODEEPDATA:godeep/bt/bonds.json on
// the Mac).
type BondStore interface {
	Load(ctx context.Context) ([]Bond, error)
	Save(ctx context.Context, bonds []Bond) error
}

// EncodeBonds and DecodeBonds are the bonds file's format.
func EncodeBonds(bs []Bond) ([]byte, error) {
	b, err := json.MarshalIndent(struct {
		Bonds []Bond `json:"bonds"`
	}{bs}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func DecodeBonds(data []byte) ([]Bond, error) {
	var f struct {
		Bonds []Bond `json:"bonds"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("bluetooth: bonds: %w", err)
	}
	for i := range f.Bonds {
		if _, err := f.Bonds[i].address(); err != nil {
			return nil, err
		}
		if _, err := f.Bonds[i].key(); err != nil {
			return nil, err
		}
	}
	return f.Bonds, nil
}

// ParseBlueZInfo reads a BlueZ device file (/var/lib/bluetooth/ADAPTER/
// DEVICE/info) into a Bond for addr, so a mouse bonded under Linux on
// this Mac keeps working under godeep: both use the controller's public
// address, so the mouse sees the same host. BlueZ writes a key's bytes in
// the order the kernel holds them, which is the order sent (and a Bond's).
func ParseBlueZInfo(addr string, info []byte) (Bond, error) {
	b := Bond{Addr: strings.ToUpper(addr), From: "bluez import"}
	sections := map[string]map[string]string{}
	cur := ""
	sc := bufio.NewScanner(strings.NewReader(string(info)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = line[1 : len(line)-1]
			if sections[cur] == nil {
				sections[cur] = map[string]string{}
			}
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && cur != "" {
			sections[cur][k] = v
		}
	}
	g := sections["General"]
	b.Name = g["Name"]
	b.AddrType = "public"
	if t := g["AddressType"]; t == "static" || t == "random" {
		b.AddrType = "random"
	}
	// The key this host uses as central: LongTermKey (legacy pairing's
	// key from the peripheral), else the Secure Connections key BlueZ
	// files under PeripheralLongTermKey (one key both ways).
	var ltk map[string]string
	for _, s := range []string{"LongTermKey", "PeripheralLongTermKey", "SlaveLongTermKey"} {
		if sections[s] != nil && sections[s]["Key"] != "" {
			ltk = sections[s]
			break
		}
	}
	if ltk == nil {
		// a classic device: BlueZ keeps the link key as HCI carries it
		lk := sections["LinkKey"]
		if lk == nil || lk["Key"] == "" {
			return Bond{}, errors.New("bluetooth: no long-term key or link key in the BlueZ file")
		}
		key, err := keyHex(lk["Key"])
		if err != nil {
			return Bond{}, err
		}
		b.AddrType, b.LinkKey = "bredr", key
		if t, err := strconv.Atoi(lk["Type"]); err == nil {
			b.KeyType = t
			b.Auth, b.SC = authenticatedKey(byte(t)), t >= 7
		}
		return b, nil // the HID descriptor is read over SDP at the first connection
	}
	key, err := keyHex(ltk["Key"])
	if err != nil {
		return Bond{}, err
	}
	b.LTK = key
	if v, err := strconv.ParseUint(ltk["EDiv"], 10, 16); err == nil {
		b.EDiv = uint16(v)
	}
	if v, err := strconv.ParseUint(ltk["Rand"], 10, 64); err == nil {
		b.Rand = v
	}
	auth, _ := strconv.Atoi(ltk["Authenticated"])
	b.SC = auth >= 2 // BlueZ: 2 and 3 are P-256 (Secure Connections) keys
	if irk := sections["IdentityResolvingKey"]["Key"]; irk != "" {
		if k, err := keyHex(irk); err == nil {
			b.IRK = k
		}
	}
	return b, nil
}

// keyHex checks a 16-byte key in hex and returns it in lower case.
func keyHex(s string) (string, error) {
	v, err := hex.DecodeString(s)
	if err != nil || len(v) != 16 {
		return "", fmt.Errorf("bluetooth: bad key %q", s)
	}
	return hex.EncodeToString(v), nil
}
