package archive

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
)

/*
WinZip AES, the format of PHP's ZipArchive::EM_AES_256: each file is
salt | 2-byte password check | AES-CTR(compressed contents) | first 10 bytes of HMAC-SHA1(ciphertext).
PBKDF2-HMAC-SHA1 with 1000 rounds derives cipher key | HMAC key | password check from the password and salt.
Unlike the usual CTR mode, the counter is little-endian and starts at 1.
*/
const (
	aesMethod        = 99
	aesExtraID       = 0x9901
	aesExtraLength   = 7
	aesVendorVersion = 1
	aes256           = 3
	aesRounds        = 1000
	aesCheckLength   = 2
	aesMACLength     = 10
)

type aesKeys struct {
	cipher []byte
	mac    []byte
	check  []byte
}

func aesKeyLength(strength byte) int {
	return 8 + 8*int(strength)
}

func deriveAESKeys(password string, salt []byte, strength byte) (aesKeys, error) {
	length := aesKeyLength(strength)
	derived, err := pbkdf2.Key(sha1.New, password, salt, aesRounds, 2*length+aesCheckLength)
	if err != nil {
		return aesKeys{}, err
	}

	return aesKeys{cipher: derived[:length], mac: derived[length : 2*length], check: derived[2*length:]}, nil
}

func aesExtra(method uint16) []byte {
	extra := binary.LittleEndian.AppendUint16(nil, aesExtraID)
	extra = binary.LittleEndian.AppendUint16(extra, aesExtraLength)
	extra = binary.LittleEndian.AppendUint16(extra, aesVendorVersion)
	extra = append(extra, 'A', 'E', aes256)

	return binary.LittleEndian.AppendUint16(extra, method)
}

func parseAESExtra(extra []byte) (version, method uint16, strength byte, err error) {
	for len(extra) >= 4 {
		id, length := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if length > len(extra) {
			break
		}
		if id == aesExtraID && length >= aesExtraLength {
			strength := extra[4]
			if strength < 1 || strength > aes256 {
				break
			}

			return binary.LittleEndian.Uint16(extra), binary.LittleEndian.Uint16(extra[5:]), strength, nil
		}
		extra = extra[length:]
	}

	return 0, 0, 0, damaged(errors.New("its encryption details are missing"))
}

type littleEndianCTR struct {
	block   cipher.Block
	counter [aes.BlockSize]byte
	stream  [aes.BlockSize]byte
	used    int
}

func newLittleEndianCTR(key []byte) (*littleEndianCTR, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	return &littleEndianCTR{block: block, used: aes.BlockSize}, nil
}

func (c *littleEndianCTR) XORKeyStream(dst, src []byte) {
	for len(src) > 0 {
		if c.used == aes.BlockSize {
			binary.LittleEndian.PutUint64(c.counter[:], binary.LittleEndian.Uint64(c.counter[:])+1)
			c.block.Encrypt(c.stream[:], c.counter[:])
			c.used = 0
		}
		n := subtle.XORBytes(dst, src, c.stream[c.used:])
		c.used += n
		dst, src = dst[n:], src[n:]
	}
}

type aesWriter struct {
	compressor *flate.Writer
	target     io.Writer
	mac        hash.Hash
	head       []byte
}

func newAESWriter(w io.Writer, password string) (io.WriteCloser, error) {
	salt := make([]byte, aesKeyLength(aes256)/2)
	_, _ = rand.Read(salt)
	keys, err := deriveAESKeys(password, salt, aes256)
	if err != nil {
		return nil, err
	}
	stream, err := newLittleEndianCTR(keys.cipher)
	if err != nil {
		return nil, err
	}

	mac := hmac.New(sha1.New, keys.mac)
	compressor, err := flate.NewWriter(cipher.StreamWriter{S: stream, W: io.MultiWriter(w, mac)}, flate.DefaultCompression)
	if err != nil {
		return nil, err
	}

	return &aesWriter{compressor: compressor, target: w, mac: mac, head: append(salt, keys.check...)}, nil
}

func (w *aesWriter) Write(p []byte) (int, error) {
	if err := w.writeHead(); err != nil {
		return 0, err
	}

	return w.compressor.Write(p)
}

func (w *aesWriter) Close() error {
	if err := w.writeHead(); err != nil {
		return err
	}
	if err := w.compressor.Close(); err != nil {
		return err
	}
	_, err := w.target.Write(w.mac.Sum(nil)[:aesMACLength])

	return err
}

// The archive creates its compressors before it writes the file's header, so nothing may be written until then.
func (w *aesWriter) writeHead() error {
	_, err := w.target.Write(w.head)
	w.head = nil

	return err
}

type aesReader struct {
	contents io.ReadCloser
	rest     io.Reader
	raw      io.Reader
	mac      hash.Hash
	checksum hash.Hash32
	want     uint32
	checked  bool
}

func newAESReader(file *zip.File, password string) (io.ReadCloser, error) {
	version, method, strength, err := parseAESExtra(file.Extra)
	if err != nil {
		return nil, err
	}
	raw, err := file.OpenRaw()
	if err != nil {
		return nil, damaged(err)
	}
	head := make([]byte, aesKeyLength(strength)/2+aesCheckLength)
	length := int64(file.CompressedSize64) - int64(len(head)) - aesMACLength
	if length < 0 {
		return nil, damaged(io.ErrUnexpectedEOF)
	}
	if _, err := io.ReadFull(raw, head); err != nil {
		return nil, damaged(err)
	}

	salt, check := head[:len(head)-aesCheckLength], head[len(head)-aesCheckLength:]
	keys, err := deriveAESKeys(password, salt, strength)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(keys.check, check) {
		return nil, errors.New("the password for the backup is wrong")
	}
	stream, err := newLittleEndianCTR(keys.cipher)
	if err != nil {
		return nil, err
	}

	mac := hmac.New(sha1.New, keys.mac)
	ciphertext := io.TeeReader(io.LimitReader(raw, length), mac)
	plaintext := cipher.StreamReader{S: stream, R: ciphertext}
	reader := &aesReader{rest: ciphertext, raw: raw, mac: mac, checksum: crc32.NewIEEE()}
	if version == aesVendorVersion {
		reader.want = file.CRC32
	}
	switch method {
	case zip.Deflate:
		reader.contents = flate.NewReader(plaintext)
	case zip.Store:
		reader.contents = io.NopCloser(plaintext)
	default:
		return nil, damaged(zip.ErrAlgorithm)
	}

	return reader, nil
}

func (r *aesReader) Read(p []byte) (int, error) {
	n, err := r.contents.Read(p)
	r.checksum.Write(p[:n])
	if errors.Is(err, io.EOF) && !r.checked {
		r.checked = true
		if failure := r.verify(); failure != nil {
			return n, failure
		}
	}

	return n, err
}

func (r *aesReader) verify() error {
	if _, err := io.Copy(io.Discard, r.rest); err != nil {
		return err
	}
	mac := make([]byte, aesMACLength)
	if _, err := io.ReadFull(r.raw, mac); err != nil {
		return err
	}
	if !bytes.Equal(mac, r.mac.Sum(nil)[:aesMACLength]) || (r.want != 0 && r.want != r.checksum.Sum32()) {
		return zip.ErrChecksum
	}

	return nil
}

func (r *aesReader) Close() error {
	return r.contents.Close()
}
