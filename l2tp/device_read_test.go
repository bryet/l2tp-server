//go:build linux && with_gvisor

package l2tp

import (
	"bytes"
	"io"
	"testing"

	"github.com/sagernet/gvisor/pkg/buffer"
	gs "github.com/sagernet/gvisor/pkg/tcpip/stack"
)

func TestPacketDeviceReadCopiesPacketWithoutHeaderReserve(t *testing.T) {
	d := newPacketDevice(t.Context(), 1400)
	defer d.Close()

	// The first view holds both unused reserve and the pushed header. The
	// following two views hold the payload.
	payload := buffer.MakeWithData([]byte("first"))
	second := buffer.MakeWithData([]byte("second"))
	payload.Merge(&second)
	pkt := gs.NewPacketBuffer(gs.PacketBufferOptions{ReserveHeaderBytes: 64, Payload: payload})
	defer pkt.DecRef()
	header := bytes.Repeat([]byte{0x45}, 20)
	copy(pkt.NetworkHeader().Push(len(header)), header)
	want := append(header, "firstsecond"...)

	if _, err := d.WritePacket(pkt); err != nil {
		t.Fatal(err)
	}
	short := bytes.Repeat([]byte{0xff}, len(want)-1)
	if n, err := d.Read(short); n != 0 || err != io.ErrShortBuffer {
		t.Fatalf("short read = %d, %v", n, err)
	}
	if !bytes.Equal(short, bytes.Repeat([]byte{0xff}, len(short))) {
		t.Fatal("short read modified the destination")
	}

	if _, err := d.WritePacket(pkt); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if n, err := d.Read(got); n != len(want) || err != nil || !bytes.Equal(got, want) {
		t.Fatalf("read = %d, %v, %x, want %x", n, err, got, want)
	}
}

func BenchmarkPacketDeviceRead(b *testing.B) {
	d := newPacketDevice(b.Context(), 1400)
	defer d.Close()
	payload := buffer.MakeWithData(make([]byte, 1380))
	pkt := gs.NewPacketBuffer(gs.PacketBufferOptions{ReserveHeaderBytes: 64, Payload: payload})
	defer pkt.DecRef()
	pkt.NetworkHeader().Push(20)[0] = 0x45
	dst := make([]byte, 1400)
	b.ReportAllocs()
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		if _, err := d.WritePacket(pkt); err != nil {
			b.Fatal(err)
		}
		if n, err := d.Read(dst); n != len(dst) || err != nil || dst[0] != 0x45 {
			b.Fatalf("read = %d, %v, first byte = %x", n, err, dst[0])
		}
	}
}
