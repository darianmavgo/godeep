// Package webrtc wraps pure-Go github.com/pion/webrtc/v4 (CGO_ENABLED=0) for
// the browser's JS RTCPeerConnection / RTCDataChannel APIs (GM8).
package webrtc

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"

	"github.com/pion/ice/v4"
	pion "github.com/pion/webrtc/v4"
)

// Callbacks receives asynchronous Pion WebRTC events for bridging to JS.
type Callbacks struct {
	OnICECandidate       func(pcID int, candJSON string)
	OnStateChange        func(pcID int, connState, iceState, iceGather, sigState string)
	OnDataChannel        func(pcID, dcID int, label string)
	OnDataChannelOpen    func(dcID int)
	OnDataChannelMessage func(dcID int, isBinary bool, data []byte)
	OnDataChannelClose   func(dcID int)
	OnTrack              func(pcID int, trackID, kind, streamID string)
}

type peerEntry struct {
	api         *pion.API
	said, meant string // the last description made, as the page has it and as it is
	id          int
	pc          *pion.PeerConnection
	bridge      *MediaBridge
	gone        bool // closed: no more names. names has its lock
}

// Manager owns active RTCPeerConnection and RTCDataChannel handles for one page.
type Manager struct {
	cb     Callbacks
	mu     sync.Mutex
	nextPC int
	nextDC int
	peers  map[int]*peerEntry
	dcs    map[int]*pion.DataChannel
	sounds map[string]*sentSound // by track
	mdns   ice.MulticastDNSMode

	offline func() bool // see SetOffline
}

// NewManager creates an initialized WebRTC manager.
func NewManager(cb Callbacks) *Manager {
	return &Manager{
		cb:    cb,
		mdns:  ice.MulticastDNSModeQueryAndGather,
		peers: map[int]*peerEntry{},
		dcs:   map[int]*pion.DataChannel{},
	}
}

type jsConfig struct {
	ICEServers []struct {
		URLs       any    `json:"urls"`
		Username   string `json:"username"`
		Credential string `json:"credential"`
	} `json:"iceServers"`
}

func parseConfig(cfgJSON string) pion.Configuration {
	var cfg pion.Configuration
	if strings.TrimSpace(cfgJSON) == "" || cfgJSON == "{}" {
		return cfg
	}
	var jc jsConfig
	if err := json.Unmarshal([]byte(cfgJSON), &jc); err != nil {
		return cfg
	}
	for _, s := range jc.ICEServers {
		var urls []string
		switch v := s.URLs.(type) {
		case string:
			if v != "" {
				urls = append(urls, v)
			}
		case []any:
			for _, item := range v {
				if str, ok := item.(string); ok && str != "" {
					urls = append(urls, str)
				}
			}
		}
		if len(urls) == 0 {
			continue
		}
		srv := pion.ICEServer{URLs: urls}
		if s.Username != "" {
			srv.Username = s.Username
		}
		if s.Credential != "" {
			srv.Credential = s.Credential
			srv.CredentialType = pion.ICECredentialTypePassword
		}
		cfg.ICEServers = append(cfg.ICEServers, srv)
	}
	return cfg
}

// NewPeer creates a new Pion PeerConnection and returns its handle ID.
func (m *Manager) NewPeer(cfgJSON string) (int, error) {
	var set pion.SettingEngine
	set.SetICEMulticastDNSMode(m.mdns)
	if n := m.network(); n != nil {
		set.SetNet(n)
	}
	ent := &peerEntry{}
	set.SetMulticastDNSHostName(ent.nameFor(netip.Addr{}))
	api := pion.NewAPI(pion.WithSettingEngine(set))
	pc, err := api.NewPeerConnection(parseConfig(cfgJSON))
	if err != nil {
		ent.forget()
		return 0, fmt.Errorf("webrtc: new peer: %w", err)
	}
	m.mu.Lock()
	m.nextPC++
	id := m.nextPC
	ent.id, ent.pc, ent.api = id, pc, api
	m.peers[id] = ent
	m.mu.Unlock()

	emit := func(gathering pion.ICEGatheringState) {
		if m.cb.OnStateChange == nil {
			return
		}
		m.cb.OnStateChange(
			id,
			strings.ToLower(pc.ConnectionState().String()),
			strings.ToLower(pc.ICEConnectionState().String()),
			strings.ToLower(gathering.String()),
			strings.ToLower(pc.SignalingState().String()),
		)
	}

	emitState := func() { emit(pc.ICEGatheringState()) }

	pc.OnICECandidate(func(c *pion.ICECandidate) {
		if m.cb.OnICECandidate == nil {
			return
		}
		if c == nil {
			m.cb.OnICECandidate(id, "")
			return
		}
		said := c.ToJSON()
		said.Candidate = hideAddress(said.Candidate, ent.nameFor)
		b, err := json.Marshal(said)
		if err == nil {
			m.cb.OnICECandidate(id, string(b))
		}
	})
	pc.OnConnectionStateChange(func(pion.PeerConnectionState) { emitState() })
	pc.OnICEConnectionStateChange(func(pion.ICEConnectionState) { emitState() })
	pc.OnICEGatheringStateChange(emit)
	pc.OnSignalingStateChange(func(pion.SignalingState) { emitState() })

	pc.OnDataChannel(func(dc *pion.DataChannel) {
		dcID := m.registerDC(dc)
		if m.cb.OnDataChannel != nil {
			m.cb.OnDataChannel(id, dcID, dc.Label())
		}
		m.wireDC(dcID, dc)
	})

	pc.OnTrack(func(tr *pion.TrackRemote, _ *pion.RTPReceiver) {
		m.mu.Lock()
		var br *MediaBridge
		if ent := m.peers[id]; ent != nil {
			br = ent.bridge
		}
		m.mu.Unlock()
		if br != nil {
			br.HandleRemoteTrack(tr)
		}
		if m.cb.OnTrack != nil {
			m.cb.OnTrack(id, tr.ID(), tr.Kind().String(), tr.StreamID())
		}
	})

	return id, nil
}

func (m *Manager) registerDC(dc *pion.DataChannel) int {
	m.mu.Lock()
	m.nextDC++
	id := m.nextDC
	m.dcs[id] = dc
	m.mu.Unlock()
	return id
}

func (m *Manager) wireDC(dcID int, dc *pion.DataChannel) {
	dc.OnOpen(func() {
		if m.cb.OnDataChannelOpen != nil {
			m.cb.OnDataChannelOpen(dcID)
		}
	})
	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if m.cb.OnDataChannelMessage != nil {
			cp := append([]byte(nil), msg.Data...)
			m.cb.OnDataChannelMessage(dcID, !msg.IsString, cp)
		}
	})
	dc.OnClose(func() {
		m.mu.Lock()
		delete(m.dcs, dcID)
		m.mu.Unlock()
		if m.cb.OnDataChannelClose != nil {
			m.cb.OnDataChannelClose(dcID)
		}
	})
}

func (m *Manager) getPeer(id int) (*pion.PeerConnection, error) {
	m.mu.Lock()
	ent := m.peers[id]
	m.mu.Unlock()
	if ent == nil {
		return nil, fmt.Errorf("webrtc: unknown peer %d", id)
	}
	return ent.pc, nil
}

// CreateOffer generates an SDP offer.
func (m *Manager) CreateOffer(pcID int) (string, string, error) {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return "", "", err
	}
	desc, err := pc.CreateOffer(nil)
	if err != nil {
		return "", "", err
	}
	return strings.ToLower(desc.Type.String()), m.hide(pcID, desc.SDP), nil
}

// CreateAnswer generates an SDP answer.
func (m *Manager) CreateAnswer(pcID int) (string, string, error) {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return "", "", err
	}
	desc, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", "", err
	}
	return strings.ToLower(desc.Type.String()), m.hide(pcID, desc.SDP), nil
}

func parseSDPType(s string) pion.SDPType {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "offer":
		return pion.SDPTypeOffer
	case "pranswer":
		return pion.SDPTypePranswer
	case "answer":
		return pion.SDPTypeAnswer
	case "rollback":
		return pion.SDPTypeRollback
	default:
		return pion.SDPTypeOffer
	}
}

// SetLocalDescription applies a local SDP offer/answer.
func (m *Manager) SetLocalDescription(pcID int, sdpType, sdp string) error {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return err
	}
	return pc.SetLocalDescription(pion.SessionDescription{
		Type: parseSDPType(sdpType),
		SDP:  m.whole(pcID, sdp),
	})
}

// SetRemoteDescription applies a remote SDP offer/answer.
func (m *Manager) SetRemoteDescription(pcID int, sdpType, sdp string) error {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return err
	}
	before := len(pc.GetTransceivers())
	if err := pc.SetRemoteDescription(pion.SessionDescription{
		Type: parseSDPType(sdpType),
		SDP:  revealAll(sdp),
	}); err != nil {
		return err
	}
	// What the other side only receives sends nothing here until the page adds
	// a track to it; Pion would say that it does.
	for at, t := range pc.GetTransceivers() {
		if at < before || t.Direction() != pion.RTPTransceiverDirectionSendonly {
			continue
		}
		if t.Sender() == nil {
			if err := m.SetSending(pcID, at, true); err != nil {
				return err
			}
		}
		if err := m.SetSending(pcID, at, false); err != nil {
			return err
		}
	}
	return nil
}

// AddICECandidate adds a remote ICE candidate from JSON.
func (m *Manager) AddICECandidate(pcID int, candJSON string) error {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(candJSON) == "" {
		return nil
	}
	var init pion.ICECandidateInit
	if err := json.Unmarshal([]byte(candJSON), &init); err != nil {
		return err
	}
	var errs []error
	all := reveal(init.Candidate)
	for _, c := range all {
		init.Candidate = c
		if err := pc.AddICECandidate(init); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) < max(1, len(all)) {
		return nil
	}
	return errs[0]
}

// CreateDataChannel opens an SCTP data channel on pcID and returns its handle ID.
func (m *Manager) CreateDataChannel(pcID int, label string) (int, error) {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return 0, err
	}
	dc, err := pc.CreateDataChannel(label, nil)
	if err != nil {
		return 0, err
	}
	dcID := m.registerDC(dc)
	m.wireDC(dcID, dc)
	return dcID, nil
}

// DataChannelSendText sends a UTF-8 text message over an SCTP DataChannel.
func (m *Manager) DataChannelSendText(dcID int, msg string) error {
	m.mu.Lock()
	dc := m.dcs[dcID]
	m.mu.Unlock()
	if dc == nil {
		return fmt.Errorf("webrtc: unknown data channel %d", dcID)
	}
	return dc.SendText(msg)
}

// DataChannelSendBinary sends a binary payload over an SCTP DataChannel.
func (m *Manager) DataChannelSendBinary(dcID int, data []byte) error {
	m.mu.Lock()
	dc := m.dcs[dcID]
	m.mu.Unlock()
	if dc == nil {
		return fmt.Errorf("webrtc: unknown data channel %d", dcID)
	}
	return dc.Send(data)
}

// DataChannelClose closes an SCTP DataChannel.
func (m *Manager) DataChannelClose(dcID int) error {
	m.mu.Lock()
	dc := m.dcs[dcID]
	delete(m.dcs, dcID)
	m.mu.Unlock()
	if dc == nil {
		return nil
	}
	return dc.Close()
}

// GetStats returns the current Pion stats report as JSON.
func (m *Manager) GetStats(pcID int) (string, error) {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(hideStats(pc.GetStats()))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ClosePeer closes one PeerConnection.
func (m *Manager) ClosePeer(pcID int) {
	m.mu.Lock()
	ent := m.peers[pcID]
	delete(m.peers, pcID)
	m.mu.Unlock()
	if ent != nil {
		_ = ent.pc.Close()
		ent.forget()
		if ent.bridge != nil {
			ent.bridge.Stop()
		}
	}
}

// Close closes every PeerConnection managed by m.
func (m *Manager) Close() {
	m.mu.Lock()
	all := make([]*peerEntry, 0, len(m.peers))
	for _, ent := range m.peers {
		all = append(all, ent)
	}
	m.peers = map[int]*peerEntry{}
	m.dcs = map[int]*pion.DataChannel{}
	m.mu.Unlock()
	for _, ent := range all {
		_ = ent.pc.Close()
		ent.forget()
		if ent.bridge != nil {
			ent.bridge.Stop()
		}
	}
}
