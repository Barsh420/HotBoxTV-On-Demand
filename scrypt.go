package main

// scrypt (RFC 7914) with PBKDF2-HMAC-SHA256, built in so the app needs no outside Go packages.
// Gives exactly the same result as Node's crypto.scryptSync used by server.js, so data files are interchangeable.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/bits"
)

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	dk := make([]byte, 0, blocks*hLen)
	u := make([]byte, hLen)
	var ctr [4]byte
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(ctr[:], uint32(block))
		prf.Write(ctr[:])
		dk = prf.Sum(dk)
		t := dk[len(dk)-hLen:]
		copy(u, t)
		for i := 2; i <= iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for x := range u {
				t[x] ^= u[x]
			}
		}
	}
	return dk[:keyLen]
}

// salsaXOR applies Salsa20/8 to tmp XOR in, writes the result to out and keeps it in tmp.
func salsaXOR(tmp *[16]uint32, in, out []uint32) {
	var w [16]uint32
	for i := range w {
		w[i] = tmp[i] ^ in[i]
	}
	x := w
	r := bits.RotateLeft32
	for i := 0; i < 8; i += 2 {
		x[4] ^= r(x[0]+x[12], 7)
		x[8] ^= r(x[4]+x[0], 9)
		x[12] ^= r(x[8]+x[4], 13)
		x[0] ^= r(x[12]+x[8], 18)
		x[9] ^= r(x[5]+x[1], 7)
		x[13] ^= r(x[9]+x[5], 9)
		x[1] ^= r(x[13]+x[9], 13)
		x[5] ^= r(x[1]+x[13], 18)
		x[14] ^= r(x[10]+x[6], 7)
		x[2] ^= r(x[14]+x[10], 9)
		x[6] ^= r(x[2]+x[14], 13)
		x[10] ^= r(x[6]+x[2], 18)
		x[3] ^= r(x[15]+x[11], 7)
		x[7] ^= r(x[3]+x[15], 9)
		x[11] ^= r(x[7]+x[3], 13)
		x[15] ^= r(x[11]+x[7], 18)

		x[1] ^= r(x[0]+x[3], 7)
		x[2] ^= r(x[1]+x[0], 9)
		x[3] ^= r(x[2]+x[1], 13)
		x[0] ^= r(x[3]+x[2], 18)
		x[6] ^= r(x[5]+x[4], 7)
		x[7] ^= r(x[6]+x[5], 9)
		x[4] ^= r(x[7]+x[6], 13)
		x[5] ^= r(x[4]+x[7], 18)
		x[11] ^= r(x[10]+x[9], 7)
		x[8] ^= r(x[11]+x[10], 9)
		x[9] ^= r(x[8]+x[11], 13)
		x[10] ^= r(x[9]+x[8], 18)
		x[12] ^= r(x[15]+x[14], 7)
		x[13] ^= r(x[12]+x[15], 9)
		x[14] ^= r(x[13]+x[12], 13)
		x[15] ^= r(x[14]+x[13], 18)
	}
	for i := range x {
		x[i] += w[i]
		out[i] = x[i]
		tmp[i] = x[i]
	}
}

func blockMix(tmp *[16]uint32, in, out []uint32, r int) {
	copy(tmp[:], in[(2*r-1)*16:])
	for i := 0; i < 2*r; i += 2 {
		salsaXOR(tmp, in[i*16:], out[i*8:])
		salsaXOR(tmp, in[i*16+16:], out[i*8+r*16:])
	}
}

func smix(b []byte, r, n int, v, xy []uint32) {
	var tmp [16]uint32
	R := 32 * r
	x := xy[:R]
	y := xy[R:]
	for i := 0; i < R; i++ {
		x[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	for i := 0; i < n; i += 2 {
		copy(v[i*R:], x)
		blockMix(&tmp, x, y, r)
		copy(v[(i+1)*R:], y)
		blockMix(&tmp, y, x, r)
	}
	last := (2*r - 1) * 16
	for i := 0; i < n; i += 2 {
		j := int(uint64(x[last]) & uint64(n-1))
		for k := 0; k < R; k++ {
			x[k] ^= v[j*R+k]
		}
		blockMix(&tmp, x, y, r)
		j = int(uint64(y[last]) & uint64(n-1))
		for k := 0; k < R; k++ {
			y[k] ^= v[j*R+k]
		}
		blockMix(&tmp, y, x, r)
	}
	for i := 0; i < R; i++ {
		binary.LittleEndian.PutUint32(b[i*4:], x[i])
	}
}

// scryptKey derives a key like golang.org/x/crypto/scrypt.Key.
func scryptKey(password, salt []byte, n, r, p, keyLen int) ([]byte, error) {
	if n <= 1 || n&(n-1) != 0 || r <= 0 || p <= 0 {
		return nil, errors.New("scrypt: bad parameters")
	}
	b := pbkdf2SHA256(password, salt, 1, p*128*r)
	xy := make([]uint32, 64*r)
	v := make([]uint32, 32*n*r)
	for i := 0; i < p; i++ {
		smix(b[i*128*r:], r, n, v, xy)
	}
	return pbkdf2SHA256(password, b, 1, keyLen), nil
}
