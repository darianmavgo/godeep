package webrtc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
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
	case "audio/pcmu": // what SendAudio can encode
		mime = pion.MimeTypePCMU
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
	if _, err = pc.AddTrack(tr); err == nil {
		m.sends(tr)
	}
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
	m.sends(tr)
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

// sentSound is a captured sound on its way to the peers it was added to.
type sentSound struct {
	tracks []*pion.TrackLocalStaticSample
	chunk  *PCMChunker
}

const (
	sentRate  = 8000 // of PCMU
	sentFrame = 20 * time.Millisecond
)

func (m *Manager) sends(tr *pion.TrackLocalStaticSample) {
	if tr.Codec().MimeType != pion.MimeTypePCMU {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sounds[tr.ID()]
	if s == nil {
		if m.sounds == nil {
			m.sounds = map[string]*sentSound{}
		}
		s = &sentSound{chunk: NewPCMChunker(int(sentRate * sentFrame / time.Second))}
		m.sounds[tr.ID()] = s
	}
	s.tracks = append(s.tracks, tr)
}

// SendAudio sends samples of the track to every peer that it was added to. Calls
// for one track come one after the other.
func (m *Manager) SendAudio(trackID string, mono []float32, rate int) {
	m.mu.Lock()
	s := m.sounds[trackID]
	var to []*pion.TrackLocalStaticSample
	if s != nil {
		to = slices.Clone(s.tracks)
	}
	m.mu.Unlock()
	if len(to) == 0 {
		return
	}
	s.chunk.Push(ResamplePCM(mono, rate, sentRate), func(frame []float32) bool {
		b := EncodePCMU(Float32ToInt16(frame))
		for _, tr := range to {
			_ = tr.WriteSample(media.Sample{Data: b, Duration: sentFrame}) // a peer that is gone takes nothing
		}
		return true
	})
}
