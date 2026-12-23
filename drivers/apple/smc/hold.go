package smc

import (
	"context"
	"time"
)

// PowerButtonHold is how long the Touch ID / power button must be held
// continuously before requesting a clean OS shutdown. A short press is left
// to the desktop to toggle light sleep / wake, matching macOS.
const PowerButtonHold = 2 * time.Second

// watchHold calls off when the button was pressed, no release came for
// PowerButtonHold, and the SMC says that it is still down. The events alone
// don't prove a hold: a start of the M1 Pro once shut itself down with
// nobody at the button.
func (s *SMC) watchHold(ctx context.Context, buttons <-chan bool, logf func(string, ...any), off func()) {
	hold := time.NewTimer(PowerButtonHold)
	hold.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case pressed := <-buttons:
			if pressed {
				hold.Reset(PowerButtonHold)
			} else {
				hold.Stop()
			}
		case <-hold.C:
			b, err := s.readHeld(ctx)
			if !heldNow(b, err) {
				logf("power button: no release for %v, but bHLD reads % x (%v): not shutting down", PowerButtonHold, b, err)
				continue
			}
			logf("power button: held for %v (bHLD % x): shutting down", PowerButtonHold, b)
			off()
		}
	}
}

// readHeld reads bHLD, the button's state now (Asahi macsmc-input.c).
func (s *SMC) readHeld(ctx context.Context) ([]byte, error) {
	info, err := s.Info(ctx, "bHLD")
	if err != nil {
		return nil, err
	}
	return s.Read(ctx, "bHLD", int(info.Size))
}

// heldNow is whether a read of bHLD says that the button is down. An
// unreadable key is no: the SMC itself still cuts the power on a longer hold.
func heldNow(b []byte, err error) bool {
	return err == nil && len(b) > 0 && b[0]&1 != 0
}
