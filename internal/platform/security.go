package platform

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/argon2"
)

func digest(value string) []byte {
	hash := sha256.Sum256([]byte(value))
	return hash[:]
}

func randomCode(n int) string {
	bytes := make([]byte, n)
	rand.Read(bytes)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(bytes)
}

// Bound concurrent Argon2 memory consumption independently of the HTTP connection count.
var passwordSlots = make(chan struct{}, 4)

func passwordKey(password string, salt []byte) []byte {
	passwordSlots <- struct{}{}
	defer func() { <-passwordSlots }()
	return argon2.IDKey([]byte(password), salt, 2, 32*1024, 2, 32)
}

func PasswordHash(password string) (string, error) {
	if len(password) < 8 || len(password) > 128 || strings.TrimSpace(password) == "" {
		return "", bad("PASSWORD_INVALID", "密码长度需为 8 到 128 字节")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return "argon2id.v1$" + base64.RawStdEncoding.EncodeToString(append(salt, passwordKey(password, salt)...)), nil
}

func matches(encoded, password string) bool {
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(encoded, "argon2id.v1$"))
	if err != nil || len(data) != 48 || len(password) > 128 {
		return false
	}
	return subtle.ConstantTimeCompare(passwordKey(password, data[:16]), data[16:]) == 1
}

func deliveryCipher(secret string) (cipher.AEAD, error) {
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("delivery_key 必须是 32 字节随机数据的 Base64 编码")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

type window struct {
	until time.Time
	count int
}

type loginLimiter struct {
	shared  *redis.Client
	mu      sync.Mutex
	entries map[string]window
}

// Use a short Redis deadline. Database authorization and the local quota also
// operate when the optional shared limiter is unavailable.
func (s *Server) ConfigureRedis(uri string) (func() error, error) {
	if uri == "" {
		return func() error { return nil }, nil
	}
	opts, err := redis.ParseURL(uri)
	if err != nil {
		return nil, errors.New("redis_url 格式有误")
	}
	opts.DialTimeout = 150 * time.Millisecond
	opts.ReadTimeout = 150 * time.Millisecond
	opts.WriteTimeout = 150 * time.Millisecond
	opts.ContextTimeoutEnabled = true
	opts.MaxRetries = -1
	s.limit.shared = redis.NewClient(opts)
	return s.limit.shared.Close, nil
}

func (r *request) allow(key string) bool {
	if !r.limit.local(key) {
		return false
	}
	if r.limit.shared == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r, 200*time.Millisecond)
	defer cancel()
	bucket := "ikey:limit:" + hex.EncodeToString(digest(key))
	pipe := r.limit.shared.TxPipeline()
	count := pipe.Incr(ctx, bucket)
	pipe.ExpireNX(ctx, bucket, time.Minute)
	_, err := pipe.Exec(ctx)
	return err != nil || count.Val() <= 60
}

func (l *loginLimiter) local(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.entries == nil {
		l.entries = map[string]window{}
	}
	if len(l.entries) >= 20000 {
		for k, entry := range l.entries {
			if now.After(entry.until) {
				delete(l.entries, k)
			}
		}
		if len(l.entries) >= 20000 {
			return false
		}
	}
	win := l.entries[key]
	if win.until.Before(now) {
		win = window{until: now.Add(time.Minute)}
	}
	win.count++
	l.entries[key] = win
	return win.count <= 60
}
