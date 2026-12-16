package qrcode

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// The golden hashes below are of codes that were compared module by module
// with the encoder of rsc.io/qr v0.2.0 (coding.Plan with the
// same version, level M and mask) on 2026-12-10, for every mask and 98
// lengths covering versions 1 to 20. That comparison needed the library
// only once; these hashes keep the encoder from drifting without it.
var golden = []struct {
	text   string
	size   int
	hashes [8]string
}{
	{
		text: "otpauth://totp/Example:ada@example.com?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Example&algorithm=SHA1&digits=6&period=30",
		size: 49,
		hashes: [8]string{
			"d0ee1afd5f37c56506563322a7c09c095a1d0a2c59d7c07abf4e1cc2331f413d",
			"7c4f52821065898abd2edd7605f1277236c31f9d14329d0a36a1a3016da37298",
			"0109c049388f2ce6fd374ca60ce33d44ac2dbd1d44cd4ad56dbdea09722955b6",
			"911425b0b79c59539b2eb541ffd29a039024272a0b534f5182595d5c1b5f2caa",
			"ee58f2e53ff7f851fcba268df3c58c03c0bda4758883bd400c13a1f7a0a7f269",
			"418beb6370d2c5ff9671e86b3e704ce574da9b0c14e830d3a938858e9c9f9a53",
			"d32dec3ec206e3e4e3b03a21d123e4649d14b49bf9c07ba9309166be794ae49e",
			"aaf1fbf590fe3abc70d498e50f1b094426ec21f46015a2cf0c1a60a1f2dced0e",
		},
	},
	{
		// The input was checked against rsc.io/qr; keep it as it is.
		text: strings.Repeat("galley ", 40),
		size: 65,
		hashes: [8]string{
			"e2fdd55c75677b8fefe492daa93e4974cf78614476106c8a4aed6d9f929186b4",
			"254f92b37d4a57571b143256d46cdfea30f6766e4b1dc34fbfcd1a19eb8b3fdf",
			"9d5a562525c1d12598215caeab74697e62538951846b92666132eb503146011c",
			"f974e8b2267fc5bf4b355e27d0245da9aaf5d6348a02eb4c2443a00c38e8edc8",
			"623702f870b75082732465288217ca046ffabddbab46cde8862df479d686810b",
			"ddd300b24f54996d7efbbf713d45e47d05220c3c3cc64c4e3a6f32e2a2a1be78",
			"44025491f731666ac9de624d4eefde608505ff5e1bd8ef472dfe08387533365c",
			"4b2e9a76004b1e5c5e907c6c1a5ee87e07c7b901a4ff7f4a4f2bf7df3f528a44",
		},
	},
}

func hashOf(c *Code) string {
	var b strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Dark(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func TestMatchesGolden(t *testing.T) {
	for _, g := range golden {
		for mask, want := range g.hashes {
			c, err := encode([]byte(g.text), mask)
			if err != nil {
				t.Fatal(err)
			}
			if c.Size != g.size || hashOf(c) != want {
				t.Errorf("%d bytes, mask %d: got size %d hash %s", len(g.text), mask, c.Size, hashOf(c))
			}
		}
		// Encode picks one of the eight.
		c, err := Encode(g.text)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, want := range g.hashes {
			found = found || hashOf(c) == want
		}
		if !found {
			t.Errorf("Encode gave a code that matches no mask")
		}
	}
}

func TestFinderPatternsAndTooLong(t *testing.T) {
	c, err := Encode("hello")
	if err != nil || c.Size != 21 {
		t.Fatalf("got %v, %v; want version 1", c, err)
	}
	// The top-left finder: a dark 7×7 ring, a light ring, a dark 3×3 core.
	for i := range 7 {
		if !c.Dark(i, 0) || !c.Dark(0, i) || !c.Dark(i, 6) || !c.Dark(6, i) {
			t.Fatal("the finder's outer ring is not dark")
		}
	}
	if c.Dark(1, 1) || !c.Dark(3, 3) || c.Dark(7, 7) {
		t.Fatal("the finder's inner rings are wrong")
	}
	if _, err := Encode(strings.Repeat("x", 667)); !errors.Is(err, ErrTooLong) {
		t.Fatalf("got %v, want ErrTooLong past version 20", err)
	}
	if _, err := Encode(strings.Repeat("x", 666)); err != nil {
		t.Fatalf("version 20 holds 666 bytes: %v", err)
	}
	if p := c.SVGPath(); !strings.HasPrefix(p, "M4 4h7v1h-7z") {
		t.Fatalf("the path starts %q, want the finder's top row inside the quiet zone", p[:min(len(p), 20)])
	}
}
