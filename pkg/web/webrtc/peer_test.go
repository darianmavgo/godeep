//go:build !windows

package webrtc

import (
	"testing"
	"time"
)

func TestPionLoopbackOfferAnswerICEAndDataChannel(t *testing.T) {
	connected := make(chan int, 4)
	received := make(chan string, 2)
	var mgr *Manager
	var pc1, pc2 int

	mgr = NewManager(Callbacks{
		OnICECandidate: func(pcID int, candJSON string) {
			if candJSON == "" {
				return
			}
			if pcID == pc1 && pc2 != 0 {
				_ = mgr.AddICECandidate(pc2, candJSON)
			} else if pcID == pc2 && pc1 != 0 {
				_ = mgr.AddICECandidate(pc1, candJSON)
			}
		},
		OnStateChange: func(pcID int, connState, _, _, _ string) {
			if connState == "connected" {
				connected <- pcID
			}
		},
		OnDataChannel: func(pcID, dcID int, label string) {
			if label != "meet-chat" {
				t.Errorf("unexpected dc label: %q", label)
			}
		},
		OnDataChannelOpen: func(dcID int) {
			_ = mgr.DataChannelSendText(dcID, "hello-from-pion")
		},
		OnDataChannelMessage: func(dcID int, isBinary bool, data []byte) {
			received <- string(data)
		},
	})
	defer mgr.Close()

	var err error
	pc1, err = mgr.NewPeer(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	pc2, err = mgr.NewPeer(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddLocalTrack(pc1, "video", "v1", "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.CreateDataChannel(pc1, "meet-chat"); err != nil {
		t.Fatal(err)
	}

	offType, offSDP, err := mgr.CreateOffer(pc1)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetLocalDescription(pc1, offType, offSDP); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetRemoteDescription(pc2, offType, offSDP); err != nil {
		t.Fatal(err)
	}
	ansType, ansSDP, err := mgr.CreateAnswer(pc2)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetLocalDescription(pc2, ansType, ansSDP); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetRemoteDescription(pc1, ansType, ansSDP); err != nil {
		t.Fatal(err)
	}

	select {
	case msg := <-received:
		if msg != "hello-from-pion" {
			t.Fatalf("received = %q, want hello-from-pion", msg)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for Pion DataChannel message")
	}

	select {
	case <-connected:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for Pion connectionState=connected")
	}
}
