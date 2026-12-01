// Package sessionsync 把本机 AI 会话跨设备同步到用户指定的文件夹
// （iCloud / 坚果云等同步盘目录）。每个会话的 transcript 与附属文件
// 打包为 tar.gz，用口令派生密钥做 AES-256-GCM 分块加密后写入目标目录，
// 云端只见密文。推送与拉取都只做增量新增，从不删除。
//
// 目录布局（target 下）：
//
//	CachePalSessions/manifest.json          共享索引
//	CachePalSessions/<agent>/<id>.cspack    加密包
//	CachePalSessions/<agent>/<id>.conflict-<ts>.cspack  冲突留档
package sessionsync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
)

const (
	// Magic 是密文头 8 字节：7 字节标识 + 1 字节格式版本。
	Magic = "CPSYNC1\x01"
	// chunkSize 是单个 GCM 分块的最大明文长度（4 MiB）。
	chunkSize = 4 << 20
	// Iterations 是 PBKDF2-SHA256 的迭代次数。
	Iterations = 600000
	saltLen    = 16
	nonceLen   = 12
	keyLen     = 32
	// headerLen 是密文头总长：magic 8 + salt 16。
	headerLen = 8 + saltLen
)

// ErrWrongPassphrase 表示口令不匹配（首个分块认证失败）。
var ErrWrongPassphrase = errors.New("wrong passphrase or corrupted data")

// deriveKey 由口令与盐派生 AES-256 密钥。仅依赖 stdlib（Go 1.24+ crypto/pbkdf2）。
func deriveKey(passphrase string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(func() hash.Hash { return sha256.New() },
		passphrase, salt, Iterations, keyLen)
}

// newCipher 用口令与盐构造 GCM。
func newCipher(passphrase string, salt []byte) (cipher.AEAD, error) {
	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// chunkAAD 把分块序号编码为 AAD，阻止分块被重排、删除或复制到别处。
func chunkAAD(idx uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], idx)
	return b[:]
}

// Encrypt 把 r 的内容流式加密写入 w：头（magic+盐）之后，每个明文分块
// （≤ chunkSize）以「随机 12 字节 nonce ‖ 密文+GCM 标签」落盘。
func Encrypt(w io.Writer, r io.Reader, passphrase string) error {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	aead, err := newCipher(passphrase, salt)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, Magic); err != nil {
		return err
	}
	if _, err := w.Write(salt); err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	for idx := uint64(0); ; idx++ {
		n, rerr := io.ReadFull(r, buf)
		if n == 0 && rerr == io.EOF {
			return nil // 空明文：只有头
		}
		if n > 0 {
			nonce := make([]byte, nonceLen)
			if _, err := rand.Read(nonce); err != nil {
				return err
			}
			if _, err := w.Write(nonce); err != nil {
				return err
			}
			if _, err := w.Write(aead.Seal(nil, nonce, buf[:n], chunkAAD(idx))); err != nil {
				return err
			}
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// Decrypt 把 Encrypt 的输出流式解密写入 w。口令错误在首个分块即报错。
func Decrypt(w io.Writer, r io.Reader, passphrase string) error {
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(r, header); err != nil {
		return fmt.Errorf("short header: %w", err)
	}
	if string(header[:len(Magic)]) != Magic {
		return errors.New("not a CachePal session pack")
	}
	aead, err := newCipher(passphrase, header[len(Magic):])
	if err != nil {
		return err
	}
	// 单个密文分块最长 = nonce + chunkSize + 标签。
	ct := make([]byte, nonceLen+chunkSize+aead.Overhead())
	for idx := uint64(0); ; idx++ {
		n, rerr := io.ReadFull(r, ct)
		if n == 0 && (rerr == io.EOF || errors.Is(rerr, io.ErrUnexpectedEOF)) {
			return nil // 头之后无分块：合法（空会话）
		}
		if n < nonceLen+aead.Overhead() {
			return ErrWrongPassphrase // 尾部截断
		}
		// 尾块可能不满：只解已读到的完整分块。
		body := n - nonceLen
		plain, err := aead.Open(nil, ct[:nonceLen], ct[nonceLen:n], chunkAAD(idx))
		if err != nil {
			if idx == 0 {
				return ErrWrongPassphrase
			}
			return fmt.Errorf("chunk %d: %w", idx, err)
		}
		if _, err := w.Write(plain); err != nil {
			return err
		}
		_ = body
		if rerr != nil {
			if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
				return nil
			}
			return rerr
		}
	}
}
