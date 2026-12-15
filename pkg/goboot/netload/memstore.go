package netload

import (
	"crypto/sha256"
	"fmt"
	"sync"

	"godeep/pkg/goboot/netslot"
)

// MemStore keeps slots in memory for host tests.
type MemStore struct {
	mu     sync.Mutex
	active netslot.Slot
	images map[netslot.Slot][]byte
	infos  map[netslot.Slot]string
	Listen string
}

// NewMemStore returns an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{
		images: make(map[netslot.Slot][]byte),
		infos:  make(map[netslot.Slot]string),
	}
}

func (m *MemStore) WriteSlot(slot netslot.Slot, image []byte, info string) error {
	if _, ok := netslot.Parse(string(slot)); !ok {
		return fmt.Errorf("netload: bad slot %q", slot)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := append([]byte(nil), image...)
	m.images[slot] = cp
	m.infos[slot] = info
	return nil
}

func (m *MemStore) Select(slot netslot.Slot) error {
	if _, ok := netslot.Parse(string(slot)); !ok {
		return fmt.Errorf("netload: bad slot %q", slot)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.images[slot]; !ok {
		return fmt.Errorf("netload: slot %s empty", slot)
	}
	m.active = slot
	return nil
}

func (m *MemStore) Status() (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{Active: m.active, Listen: m.Listen}
	for _, s := range netslot.All() {
		img, ok := m.images[s]
		si := SlotInfo{Slot: s, Present: ok, Info: m.infos[s]}
		if ok {
			si.Bytes = len(img)
			si.SHA256 = sha256.Sum256(img)
		}
		st.Slots = append(st.Slots, si)
	}
	return st, nil
}

// Image returns a copy of the stored Image.gz, or nil.
func (m *MemStore) Image(slot netslot.Slot) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.images[slot]...)
}

// Active returns the selected slot.
func (m *MemStore) Active() netslot.Slot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// bootRecorder records Boot calls for tests.
type bootRecorder struct {
	n int
}

func (b *bootRecorder) Boot() error {
	b.n++
	return nil
}
