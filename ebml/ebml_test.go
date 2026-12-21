package ebml

import "testing"

func TestVintRoundTrip(t *testing.T) {
	for _, v := range []uint64{0, 1, 126, 127, 128, 16382, 16383, 1 << 20, 1<<56 - 2} {
		b := EncodeVint(v)
		got, n, unknown, err := ReadVint(b)
		if err != nil || got != v || n != len(b) || unknown {
			t.Fatalf("%d: got %d n=%d unknown=%v err=%v", v, got, n, unknown, err)
		}
	}
}

func TestUnknownSize(t *testing.T) {
	if _, _, unknown, _ := ReadVint([]byte{0xFF}); !unknown {
		t.Fatal("0xFF should read as unknown size")
	}
	if _, _, unknown, _ := ReadVint([]byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}); !unknown {
		t.Fatal("8-byte all ones should read as unknown size")
	}
}

func TestIDRoundTrip(t *testing.T) {
	for _, id := range []uint32{0xA3, 0x4DBB, 0x2AD7B1, 0x1F43B675} {
		got, n, err := ReadID(EncodeID(id))
		if err != nil || got != id || n != len(EncodeID(id)) {
			t.Fatalf("%X: got %X err=%v", id, got, err)
		}
	}
}

func TestChildren(t *testing.T) {
	b := append(UintElement(0xD7, 3), Element(0x86, []byte("A_AAC"))...)
	kids, err := Children(b)
	if err != nil || len(kids) != 2 || Uint(kids[0].Data) != 3 || String(kids[1].Data) != "A_AAC" {
		t.Fatalf("got %+v err=%v", kids, err)
	}
}
