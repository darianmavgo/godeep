package webrtc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	pion "github.com/pion/webrtc/v4"
)

// Transceiver is what a page may know of one transceiver of its connection.
type Transceiver struct {
	Mid       string `json:"mid"`
	Kind      string `json:"kind"`
	Direction string `json:"direction"`
	Track     string `json:"track"` // the id of the track it sends
}

// localTrack is a track to send: Opus or VP8. Nothing is sent on it until
// something writes samples. A stream "-" is none (RFC 8830).
func localTrack(kind, trackID, streamID string) (*pion.TrackLocalStaticSample, error) {
	mime := pion.MimeTypeOpus
	switch strings.ToLower(kind) {
	case "audio":
	case "video":
		mime = pion.MimeTypeVP8
	default:
		return nil, fmt.Errorf("webrtc: no track kind %q", kind)
	}
	if trackID == "" {
		trackID = rand.Text()
	}
	if streamID == "" {
		streamID = "-"
	}
	return pion.NewTrackLocalStaticSample(pion.RTPCodecCapability{MimeType: mime}, trackID, streamID)
}

// AddLocalTrack adds a track to send to the peer, in a transceiver that is
// free for it or in a new one.
func (m *Manager) AddLocalTrack(pcID int, kind, trackID, streamID string) error {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return err
	}
	tr, err := localTrack(kind, trackID, streamID)
	if err != nil {
		return err
	}
	_, err = pc.AddTrack(tr)
	return err
}

// AddTransceiver adds a transceiver of a kind that goes the given way:
// sendrecv, sendonly, recvonly or inactive.
func (m *Manager) AddTransceiver(pcID int, kind, way, trackID, streamID string) error {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return err
	}
	tr, err := localTrack(kind, trackID, streamID)
	if err != nil {
		return err
	}
	if way == "recvonly" {
		_, err = pc.AddTransceiverFromKind(tr.Kind(), pion.RTPTransceiverInit{Direction: pion.RTPTransceiverDirectionRecvonly})
		return err
	}
	dir := pion.RTPTransceiverDirectionSendrecv
	if way == "sendonly" || way == "inactive" {
		dir = pion.RTPTransceiverDirectionSendonly
	}
	t, err := pc.AddTransceiverFromTrack(tr, pion.RTPTransceiverInit{Direction: dir})
	if err == nil && way == "inactive" { // which Pion doesn't make at once
		err = pc.RemoveTrack(t.Sender())
	}
	return err
}

// Transceivers lists the peer's transceivers. The list only grows.
func (m *Manager) Transceivers(pcID int) []Transceiver {
	list := []Transceiver{}
	pc, err := m.getPeer(pcID)
	if err != nil {
		return list
	}
	for _, t := range pc.GetTransceivers() {
		out := Transceiver{Mid: t.Mid(), Kind: t.Kind().String(), Direction: t.Direction().String()}
		if s := t.Sender(); s != nil && s.Track() != nil {
			out.Track = s.Track().ID()
		}
		list = append(list, out)
	}
	return list
}

// SetSending says whether transceiver number at sends. Whether it receives
// can't be changed later: Pion has no way to say so.
func (m *Manager) SetSending(pcID, at int, on bool) error {
	m.mu.Lock()
	ent := m.peers[pcID]
	m.mu.Unlock()
	if ent == nil {
		return fmt.Errorf("webrtc: unknown peer %d", pcID)
	}
	all := ent.pc.GetTransceivers()
	if at < 0 || at >= len(all) {
		return errors.New("webrtc: no such transceiver")
	}
	t := all[at]
	switch s := t.Sender(); {
	case s != nil && !on:
		return ent.pc.RemoveTrack(s)
	case s == nil && on:
		tr, err := localTrack(t.Kind().String(), "", "")
		if err != nil {
			return err
		}
		if s, err = ent.api.NewRTPSender(tr, ent.pc.SCTP().Transport()); err != nil {
			return err
		}
		return t.SetSender(s, tr)
	}
	return nil
}
