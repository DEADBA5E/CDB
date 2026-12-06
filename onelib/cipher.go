package onelib

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"

	"github.com/cockroachdb/errors"
)

const (
	hmacSize    = 64
	ivSize      = 16
	kdfIter     = 256000
	keySize     = 32
	pageSize    = 4096
	reserveSize = ivSize + hmacSize
	saltSize    = 16
	sqliteMagic = "SQLite format 3\x00"
	usableSize  = pageSize - reserveSize
)

var password = mustDecode("cjhnZGRucjRrODQ3ODMwYXI2Y3F6YmtrMGVsNnF5dG1iM3RyYmJ4ODA1am03NHZlejY0aTVvOGZucnFyeXFscw==")

func mustDecode(s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type keys struct {
	block cipher.Block
	mac   []byte
}

func deriveKeys(salt []byte) (keys, error) {
	enc, err := pbkdf2.Key(sha512.New, password, salt, kdfIter, keySize)
	if err != nil {
		return keys{}, errors.Wrap(err, "onelib: derive key")
	}
	macSalt := make([]byte, saltSize)
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	mac, err := pbkdf2.Key(sha512.New, string(enc), macSalt, 2, keySize)
	if err != nil {
		return keys{}, errors.Wrap(err, "onelib: derive hmac key")
	}
	block, err := aes.NewCipher(enc)
	if err != nil {
		return keys{}, errors.Wrap(err, "onelib: aes")
	}
	return keys{block: block, mac: mac}, nil
}

func (k keys) sum(page []byte, pgno int) []byte {
	from := 0
	if pgno == 1 {
		from = saltSize
	}
	mac := hmac.New(sha512.New, k.mac)
	mac.Write(page[from : usableSize+ivSize])
	mac.Write(binary.LittleEndian.AppendUint32(nil, uint32(pgno)))
	return mac.Sum(nil)
}

func checkSize(n int) error {
	if n < pageSize || n%pageSize != 0 {
		return errors.Newf("onelib: size %d is not a positive multiple of %d", n, pageSize)
	}
	return nil
}

func Decrypt(data []byte) ([]byte, error) {
	if err := checkSize(len(data)); err != nil {
		return nil, err
	}
	k, err := deriveKeys(data[:saltSize])
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	for p := range len(data) / pageSize {
		src, dst := data[p*pageSize:(p+1)*pageSize], out[p*pageSize:(p+1)*pageSize]
		if !hmac.Equal(k.sum(src, p+1), src[usableSize+ivSize:]) {
			return nil, errors.Newf("onelib: page %d: hmac mismatch", p+1)
		}
		from := 0
		if p == 0 {
			from = saltSize
			copy(dst, sqliteMagic)
		}
		cipher.NewCBCDecrypter(k.block, src[usableSize:usableSize+ivSize]).CryptBlocks(dst[from:usableSize], src[from:usableSize])
	}
	return out, nil
}

func Encrypt(plain []byte) ([]byte, error) {
	if err := checkSize(len(plain)); err != nil {
		return nil, err
	}
	if string(plain[:saltSize]) != sqliteMagic || plain[20] != reserveSize {
		return nil, errors.Newf("onelib: encrypt: want a SQLite database with %d reserved bytes per page", reserveSize)
	}
	out := make([]byte, len(plain))
	if _, err := rand.Read(out[:saltSize]); err != nil {
		return nil, errors.Wrap(err, "onelib: salt")
	}
	k, err := deriveKeys(out[:saltSize])
	if err != nil {
		return nil, err
	}
	for p := range len(plain) / pageSize {
		src, dst := plain[p*pageSize:(p+1)*pageSize], out[p*pageSize:(p+1)*pageSize]
		iv := dst[usableSize : usableSize+ivSize]
		if _, err := rand.Read(iv); err != nil {
			return nil, errors.Wrap(err, "onelib: iv")
		}
		from := 0
		if p == 0 {
			from = saltSize
		}
		cipher.NewCBCEncrypter(k.block, iv).CryptBlocks(dst[from:usableSize], src[from:usableSize])
		copy(dst[usableSize+ivSize:], k.sum(dst, p+1))
	}
	return out, nil
}

func emptyDatabase() []byte {
	b := make([]byte, pageSize)
	copy(b, sqliteMagic)
	binary.BigEndian.PutUint16(b[16:], pageSize)
	b[18], b[19], b[20], b[21], b[22], b[23] = 1, 1, reserveSize, 64, 32, 32
	binary.BigEndian.PutUint32(b[24:], 1)
	binary.BigEndian.PutUint32(b[28:], 1)
	binary.BigEndian.PutUint32(b[44:], 4)
	binary.BigEndian.PutUint32(b[56:], 1)
	binary.BigEndian.PutUint32(b[92:], 1)
	binary.BigEndian.PutUint32(b[96:], 3046000)
	b[100] = 0x0d
	binary.BigEndian.PutUint16(b[105:], usableSize)
	return b
}
