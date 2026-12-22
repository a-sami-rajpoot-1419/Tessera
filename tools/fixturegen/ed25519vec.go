package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	cmted25519 "github.com/cometbft/cometbft/crypto/ed25519"
	"github.com/oasisprotocol/curve25519-voi/curve"
	"github.com/oasisprotocol/curve25519-voi/curve/scalar"
)

// The Solidity verifier must accept exactly what CometBFT accepts (SPEC §6.5),
// so every expected result below comes from CometBFT's own PubKey.VerifySignature
// (curve25519-voi, ZIP-215 options), never from a hand-written table.

const voiModule = "github.com/oasisprotocol/curve25519-voi"

type edCase struct {
	Source  string `json:"source"`
	Comment string `json:"comment"`
	PubKey  string `json:"pk"`
	Sig     string `json:"sig"`
	Msg     string `json:"msg"`
	Valid   bool   `json:"valid"`
	// Cofactorless records RFC 8032's stricter cofactorless rule, to show which
	// cases separate ZIP-215 from it. It is informational only.
	Cofactorless bool `json:"rfc8032_cofactorless"`
}

type edVectors struct {
	Description string    `json:"description"`
	Oracle      string    `json:"oracle"`
	Skipped     []string  `json:"skipped"`
	Sha512      []shaCase `json:"sha512"`
	Cases       []edCase  `json:"cases"`
}

type shaCase struct {
	Input  string `json:"input"`
	Digest string `json:"digest"`
}

func buildEd25519Vectors() (*edVectors, error) {
	dir, err := moduleDir(voiModule)
	if err != nil {
		return nil, err
	}
	td := filepath.Join(dir, "primitives", "ed25519", "testdata")
	v := &edVectors{
		Description: "Ed25519 verification vectors for the Solidity verifier. Expected results come from CometBFT v0.38.21 crypto/ed25519 (curve25519-voi, ZIP-215).",
		Oracle:      "github.com/cometbft/cometbft/crypto/ed25519 PubKey.VerifySignature",
	}
	add := func(source, comment string, pk, sig, msg []byte) {
		if len(pk) != cmted25519.PubKeySize {
			v.Skipped = append(v.Skipped, fmt.Sprintf("%s %s: public key is %d bytes", source, comment, len(pk)))
			return
		}
		v.Cases = append(v.Cases, edCase{
			Source: source, Comment: comment,
			PubKey: hex0x(pk), Sig: hex0x(sig), Msg: hex0x(msg),
			Valid:        cmted25519.PubKey(pk).VerifySignature(msg, sig),
			Cofactorless: cofactorless(pk, sig, msg),
		})
	}

	// ZIP-215's own vectors: every combination of small-order A and R encodings
	// (canonical and not) with S = 0 over "Zcash". All must verify.
	var zip [][2]string
	if err := readGz(filepath.Join(td, "zip215.json.gz"), &zip); err != nil {
		return nil, err
	}
	for i, z := range zip {
		add("zip215", fmt.Sprintf("#%d", i), mustHex(z[0]), mustHex(z[1]), []byte("Zcash"))
	}

	// C2SP ed25519vectors: edge cases in point encoding, order and reduction.
	var c2sp []struct{ A, R, S, M string }
	if err := readGz(filepath.Join(td, "ed25519vectors.json.gz"), &c2sp); err != nil {
		return nil, err
	}
	for i, c := range c2sp {
		add("c2sp", fmt.Sprintf("#%d", i), mustHex(c.A), append(mustHex(c.R), mustHex(c.S)...), []byte(c.M))
	}

	// Wycheproof EdDSA verification vectors.
	var wp struct {
		TestGroups []struct {
			Key   struct{ Pk string } `json:"key"`
			Tests []struct {
				TcID    int    `json:"tcId"`
				Comment string `json:"comment"`
				Msg     string `json:"msg"`
				Sig     string `json:"sig"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	if err := readGz(filepath.Join(td, "eddsa_test.json.gz"), &wp); err != nil {
		return nil, err
	}
	for _, g := range wp.TestGroups {
		for _, t := range g.Tests {
			add("wycheproof", fmt.Sprintf("tc%d %s", t.TcID, t.Comment), mustHex(g.Key.Pk), mustHex(t.Sig), mustHex(t.Msg))
		}
	}

	// "Taming the many EdDSAs" speccheck cases.
	var sc []struct {
		Message string `json:"message"`
		PubKey  string `json:"pub_key"`
		Sig     string `json:"signature"`
	}
	if err := readGz(filepath.Join(td, "speccheck_cases.json.gz"), &sc); err != nil {
		return nil, err
	}
	for i, c := range sc {
		add("speccheck", fmt.Sprintf("#%d", i), mustHex(c.PubKey), mustHex(c.Sig), mustHex(c.Message))
	}

	if err := generatedCases(add); err != nil {
		return nil, err
	}
	for _, n := range []int{0, 1, 3, 55, 56, 64, 111, 112, 113, 127, 128, 129, 200, 239, 240, 256, 300, 1000} {
		in := seededBytes(fmt.Sprintf("tessera-sha512-%d", n), n)
		d := sha512.Sum512(in)
		v.Sha512 = append(v.Sha512, shaCase{Input: hex0x(in), Digest: hex0x(d[:])})
	}
	return v, nil
}

// generatedCases adds seeded signatures over messages of every SHA-512 padding
// boundary, their mutations, and signatures that only cofactored (ZIP-215)
// verification accepts: R or A shifted by a point of order 8.
func generatedCases(add func(source, comment string, pk, sig, msg []byte)) error {
	torsion, err := decompress(mustHex("c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a"))
	if err != nil {
		return err
	}
	lengths := []int{0, 1, 31, 32, 63, 64, 111, 112, 113, 127, 128, 129, 175, 239, 240, 255, 256, 300}
	for i, n := range lengths {
		seed := sha256.Sum256([]byte(fmt.Sprintf("tessera-ed25519-key-%d", i)))
		priv := cmted25519.GenPrivKeyFromSecret(seed[:])
		pk := priv.PubKey().Bytes()
		msg := seededBytes(fmt.Sprintf("tessera-ed25519-msg-%d", i), n)
		sig, err := priv.Sign(msg)
		if err != nil {
			return fmt.Errorf("sign: %w", err)
		}
		name := fmt.Sprintf("len%d", n)
		add("generated", name+" valid", pk, sig, msg)
		add("generated", name+" flipped R bit", pk, flip(sig, 3), msg)
		add("generated", name+" flipped S bit", pk, flip(sig, 40), msg)
		add("generated", name+" flipped A bit", flip(pk, 7), sig, msg)
		if n > 0 {
			add("generated", name+" flipped message bit", pk, sig, flip(msg, n-1))
		}
		add("generated", name+" S plus group order", pk, addOrderToS(sig), msg)

		// Signatures built from the secret scalar directly, with torsion added.
		a, prefix := expandSeed(priv[:32])
		r := wideScalar(sha512Sum(prefix, msg))
		var rPoint curve.EdwardsPoint
		rPoint.Mul(curve.ED25519_BASEPOINT_POINT, r)
		A := decompressMust(pk)

		var rT curve.EdwardsPoint
		rT.Add(&rPoint, torsion)
		rTb := compress(&rT)
		add("generated", name+" R plus order-8 point", pk, signWith(r, a, rTb, pk, msg), msg)

		var aT curve.EdwardsPoint
		aT.Add(A, torsion)
		aTb := compress(&aT)
		add("generated", name+" A plus order-8 point", aTb, signWith(r, a, compress(&rPoint), aTb, msg), msg)
	}
	return nil
}

// signWith returns R ‖ S with S = r + H(R ‖ A ‖ M)·a mod ℓ.
func signWith(r, a *scalar.Scalar, rBytes, aBytes, msg []byte) []byte {
	k := wideScalar(sha512Sum(rBytes, aBytes, msg))
	var s scalar.Scalar
	s.Mul(k, a)
	s.Add(&s, r)
	var sb [32]byte
	if err := s.ToBytes(sb[:]); err != nil {
		panic(err)
	}
	return append(append([]byte{}, rBytes...), sb[:]...)
}

// cofactorless reports whether [S]B − [k]A == R, the RFC 8032 cofactorless check.
func cofactorless(pk, sig, msg []byte) bool {
	if len(sig) != 64 {
		return false
	}
	A, err := decompress(pk)
	if err != nil {
		return false
	}
	R, err := decompress(sig[:32])
	if err != nil {
		return false
	}
	var s scalar.Scalar
	if _, err := s.SetCanonicalBytes(sig[32:]); err != nil {
		return false
	}
	k := wideScalar(sha512Sum(sig[:32], pk, msg))
	var negA, check curve.EdwardsPoint
	negA.Neg(A)
	check.DoubleScalarMulBasepointVartime(k, &negA, &s)
	return check.Equal(R) == 1
}

func expandSeed(seed []byte) (*scalar.Scalar, []byte) {
	h := sha512.Sum512(seed)
	h[0] &= 248
	h[31] &= 127
	h[31] |= 64
	var a scalar.Scalar
	if _, err := a.SetBits(h[:32]); err != nil {
		panic(err)
	}
	return &a, h[32:]
}

func wideScalar(h []byte) *scalar.Scalar {
	var s scalar.Scalar
	if _, err := s.SetBytesModOrderWide(h); err != nil {
		panic(err)
	}
	return &s
}

func sha512Sum(parts ...[]byte) []byte {
	h := sha512.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func decompress(b []byte) (*curve.EdwardsPoint, error) {
	var c curve.CompressedEdwardsY
	if _, err := c.SetBytes(b); err != nil {
		return nil, fmt.Errorf("compressed point: %w", err)
	}
	var p curve.EdwardsPoint
	if _, err := p.SetCompressedY(&c); err != nil {
		return nil, fmt.Errorf("decompress: %w", err)
	}
	return &p, nil
}

func decompressMust(b []byte) *curve.EdwardsPoint {
	p, err := decompress(b)
	if err != nil {
		panic(err)
	}
	return p
}

func compress(p *curve.EdwardsPoint) []byte {
	var c curve.CompressedEdwardsY
	c.SetEdwardsPoint(p)
	return append([]byte{}, c[:]...)
}

// addOrderToS returns the signature with ℓ added to S (little-endian), which
// keeps the curve equation true but must be rejected (S ≥ ℓ).
func addOrderToS(sig []byte) []byte {
	order := mustHex("edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010")
	out := append([]byte{}, sig...)
	carry := 0
	for i := 0; i < 32; i++ {
		v := int(out[32+i]) + int(order[i]) + carry
		out[32+i] = byte(v)
		carry = v >> 8
	}
	return out
}

func flip(b []byte, i int) []byte {
	out := append([]byte{}, b...)
	out[i] ^= 0x01
	return out
}

func seededBytes(label string, n int) []byte {
	out := make([]byte, 0, n+32)
	for c := 0; len(out) < n; c++ {
		s := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", label, c)))
		out = append(out, s[:]...)
	}
	return out[:n]
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	if err != nil {
		panic(fmt.Sprintf("bad hex %q: %v", s, err))
	}
	return b
}

func readGz(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("gunzip %s: %w", path, err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// moduleDir finds a dependency's source in the module cache, so the vectors
// it ships are read at exactly the version in go.sum.
func moduleDir(mod string) (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", mod).Output()
	if err != nil {
		return "", fmt.Errorf("locate module %s: %w", mod, err)
	}
	dir := string(bytes.TrimSpace(out))
	if dir == "" {
		return "", fmt.Errorf("module %s is not downloaded; run go mod download", mod)
	}
	return dir, nil
}

// hex0x encodes with a 0x prefix so forge's JSON parser reads the value as bytes.
func hex0x(b []byte) string { return "0x" + hex.EncodeToString(b) }
