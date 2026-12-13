package ikev1

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlaintextErrorNotifyCannotAbortPhaseOne(t *testing.T) {
	for _, mode := range []Mode{ModeMain, ModeAggressive} {
		t.Run(string(rune('0'+mode)), func(t *testing.T) {
			var toI, toR [][]byte
			a, b := newCapture(), newCapture()
			cfg := Config{Mode: mode, PSK: []byte("secret"), LocalIP: net.IPv4(10, 0, 0, 1), PeerIP: net.IPv4(10, 0, 0, 2), Handler: a, Send: func(p []byte, _ bool) error { toR = append(toR, bytes.Clone(p)); return nil }}
			i := NewSession(cfg)
			cfg.Role = Responder
			cfg.Handler = b
			cfg.LocalIP, cfg.PeerIP = cfg.PeerIP, cfg.LocalIP
			cfg.Send = func(p []byte, _ bool) error { toI = append(toI, bytes.Clone(p)); return nil }
			r := NewSession(cfg)
			defer i.Close()
			defer r.Close()
			i.Start()
			seen := map[sessionState]bool{}
			inject := func(s *Session) {
				if s.state != stWaitMM2 && s.state != stWaitMM3 && s.state != stWaitMM4 && s.state != stWaitAM2 {
					return
				}
				seen[s.state] = true
				state := s.state
				body := make([]byte, 8)
				binary.BigEndian.PutUint32(body, doiIPsec)
				body[4] = protoISAKMP
				binary.BigEndian.PutUint16(body[6:], 14)
				exchange := uint8(exchangeMain)
				if mode == ModeAggressive {
					exchange = exchangeAggressive
				}
				s.HandleInbound(marshalMessage(header{initCookie: s.initCookie, respCookie: s.respCookie, exchange: exchange}, []payload{{typ: payloadNotify, body: body}}))
				if s.state != state || s.closed {
					t.Fatal("forged Notify aborted phase one")
				}
			}
			for round := 0; round < 30 && (i.state != stDone || r.state != stDone); round++ {
				is, rs := toI, toR
				toI, toR = nil, nil
				for _, p := range is {
					inject(i)
					i.HandleInbound(p)
				}
				for _, p := range rs {
					inject(r)
					r.HandleInbound(p)
				}
			}
			if i.state != stDone || r.state != stDone {
				t.Fatalf("handshake failed: %v/%v", i.state, r.state)
			}
			if mode == ModeMain && (!seen[stWaitMM2] || !seen[stWaitMM3] || !seen[stWaitMM4]) || mode == ModeAggressive && !seen[stWaitAM2] {
				t.Fatal("missing injection state")
			}
		})
	}
}

func TestDPDBeyondReplayCacheCapacity(t *testing.T) {
	i, r, _, _ := managedPair(t)
	i.mu.Lock()
	i.cfg.Send = func([]byte, bool) error { return nil }
	i.mu.Unlock()
	r.mu.Lock()
	r.cfg.Send = func([]byte, bool) error { return nil }
	r.mu.Unlock()
	var old []byte
	for seq := uint32(1); seq <= 5500; seq++ {
		var packet []byte
		i.mu.Lock()
		i.cfg.Send = func(p []byte, _ bool) error { packet = bytes.Clone(p); return nil }
		err := i.sendInformational([]payload{{typ: payloadNotify, body: i.buildDPDNotify(notifyRUThere, seq)}})
		i.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if seq == 1 {
			old = bytes.Clone(packet)
		}
		h, first, rest, err := parseHeader(packet)
		if err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		err = r.handleDPD(h, first, rest)
		accepted := r.peerDPDSeq
		r.mu.Unlock()
		if err != nil || accepted != seq {
			t.Fatalf("DPD %d rejected: %v", seq, err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.informationalIDs) != 4096 {
		t.Fatal("replay cache not bounded")
	}
	h, first, rest, _ := parseHeader(old)
	if err := r.handleDPD(h, first, rest); err != nil || r.peerDPDSeq != 5500 {
		t.Fatal("evicted old DPD changed sequence")
	}
}

type replayDeleteHandler struct{ deletes atomic.Int32 }

func (*replayDeleteHandler) Established(Result) {}
func (*replayDeleteHandler) Failed(error)       {}
func (h *replayDeleteHandler) DeleteESP(uint32) { h.deletes.Add(1) }

func TestDeleteReplayRejectedAfterInformationalEviction(t *testing.T) {
	i, r, _, _ := managedPair(t)
	handler := &replayDeleteHandler{}
	r.mu.Lock()
	r.cfg.ManageLifetime = false
	r.cfg.Handler = handler
	r.cfg.Send = func([]byte, bool) error { return nil }
	r.mu.Unlock()
	var packet []byte
	i.mu.Lock()
	i.cfg.Send = func(p []byte, _ bool) error { packet = bytes.Clone(p); return nil }
	body := make([]byte, 12)
	binary.BigEndian.PutUint32(body, doiIPsec)
	body[4], body[5], body[7] = protoESP, 4, 1
	binary.BigEndian.PutUint32(body[8:], 42)
	err := i.sendInformational([]payload{{typ: payloadDelete, body: body}})
	i.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	h, first, rest, _ := parseHeader(packet)
	r.mu.Lock()
	if err := r.handleDPD(h, first, rest); err != nil {
		r.mu.Unlock()
		t.Fatal(err)
	}
	delete(r.informationalIDs, h.messageID) // equivalent to ring eviction
	if err := r.handleDPD(h, first, rest); err != nil {
		r.mu.Unlock()
		t.Fatal(err)
	}
	r.mu.Unlock()
	if handler.deletes.Load() != 1 {
		t.Fatal("evicted Delete replay applied twice")
	}
}

func TestRenewedQuickModeExtendsOwnerDeadline(t *testing.T) {
	root := NewSession(Config{})
	root.dataDeadline.Store(time.Now().Add(time.Second).UnixNano())
	child := NewSession(Config{Handler: &replayDeleteHandler{}})
	child.renewalRoot = root
	child.exchangeExpiry = make(map[uint32]time.Time)
	quickHandler{parent: child, id: 1}.Established(Result{Lifetime: time.Hour})
	if time.Until(time.Unix(0, root.dataDeadline.Load())) < 59*time.Minute {
		t.Fatal("renewed Quick Mode retained old owner expiry")
	}
}

func TestLifetimeSchedulingUsesNearestEvent(t *testing.T) {
	i, _, _, _ := managedPair(t)
	i.mu.Lock()
	i.renewAt = time.Now().Add(time.Hour)
	i.ikeDeadline = time.Now().Add(2 * time.Hour)
	i.rekeyAt = time.Now().Add(30 * time.Minute)
	i.dataDeadline.Store(time.Now().Add(40 * time.Minute).UnixNano())
	i.scheduleLifetimeLocked()
	if !i.lifetimeNext.Equal(i.rekeyAt) || time.Until(i.lifetimeNext) < 20*time.Minute {
		i.mu.Unlock()
		t.Fatal("per-second lifetime polling")
	}
	id := uint32(123456)
	expiry := time.Now().Add(30 * time.Second)
	i.exchangeExpiry = map[uint32]time.Time{id: expiry}
	i.scheduleLifetimeLocked()
	if !i.lifetimeNext.Equal(expiry) {
		i.mu.Unlock()
		t.Fatal("quick expiry not scheduled")
	}
	generation := i.lifetimeGeneration
	i.scheduleLifetimeLocked()
	i.mu.Unlock()
	i.maintainGeneration(generation)
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.lifetimeNext.Equal(expiry) {
		t.Fatal("stale timer changed scheduling")
	}
}
