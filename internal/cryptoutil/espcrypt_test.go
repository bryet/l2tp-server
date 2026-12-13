package cryptoutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestESPAEADIVMonotonicAndExhaustion(t *testing.T) {
	for _, tc := range []struct {
		name string
		new  func() (ESPCrypter, error)
	}{
		{"GCM", func() (ESPCrypter, error) { return NewAESGCMESPCrypter(128, make([]byte, 20)) }},
		{"ChaCha", func() (ESPCrypter, error) { return NewChaCha20Poly1305ESPCrypter(make([]byte, 36)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crypter, err := tc.new()
			if err != nil {
				t.Fatal(err)
			}
			g := crypter.(*espAEAD)
			for seq := uint64(1); seq <= 10000; seq++ {
				packet, err := g.Seal(nil, []byte("aad"), []byte("plaintext"))
				if err != nil || binary.BigEndian.Uint64(packet[:8]) != seq {
					t.Fatalf("IV %d: %v", seq, err)
				}
				plain, err := g.Open(nil, []byte("aad"), packet)
				if err != nil || !bytes.Equal(plain, []byte("plaintext")) {
					t.Fatal("roundtrip failed")
				}
			}
			g.ivSeq = math.MaxUint64 - 1
			last, err := g.Seal(nil, nil, nil)
			if err != nil || binary.BigEndian.Uint64(last[:8]) != math.MaxUint64 {
				t.Fatal("last IV rejected")
			}
			for range 2 {
				if _, err := g.Seal(nil, nil, nil); !errors.Is(err, ErrESPNonceExhausted) {
					t.Fatal("nonce wrapped")
				}
			}
		})
	}
}

func TestMODPShortExponentAndPublicValidation(t *testing.T) {
	for _, tc := range []struct {
		group DHGroup
		bits  int
	}{{NewMODP2048(), 256}, {NewMODP3072(), 320}} {
		m := tc.group.(*modpGroup)
		pub, err := m.Generate()
		if err != nil || len(pub) != m.size || m.priv.BitLen() != tc.bits {
			t.Fatalf("exponent/public length: %v", err)
		}
		for _, bad := range [][]byte{{0}, {1}, m.prime.Bytes()} {
			if _, err := m.ComputeSecret(bad); err == nil {
				t.Fatal("invalid peer accepted")
			}
		}
	}
}
