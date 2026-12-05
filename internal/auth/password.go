// Package auth 提供密码哈希、JWT 签发校验和认证中间件。
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argon2MemoryKiB   = 19456
	argon2Iterations  = 2
	argon2Parallelism = 1
	argon2SaltLength  = 16
	argon2KeyLength   = 32
	maxPasswordBytes  = 1024

	// 解析外部哈希时的上限，防止恶意参数耗尽内存或 CPU。
	maxHashMemoryKiB   = 65536
	maxHashIterations  = 10
	maxHashParallelism = 8
	minHashLength      = 16
	maxHashLength      = 64
)

var (
	// ErrInvalidHash 表示哈希字符串格式不受支持。
	ErrInvalidHash = errors.New("密码哈希格式无效")
	// ErrIncompatibleVersion 表示 Argon2 版本不受支持。
	ErrIncompatibleVersion = errors.New("Argon2 版本不兼容")
	// ErrPasswordTooLong 表示密码长度超过上限。
	ErrPasswordTooLong = errors.New("密码长度超过上限")
)

type argonParams struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
}

// HashPassword 使用 Argon2id 生成 PHC 格式哈希。
func HashPassword(password string) (string, error) {
	if len(password) > maxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	salt := make([]byte, argon2SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("生成盐失败: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argon2Iterations, argon2MemoryKiB, argon2Parallelism, argon2KeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argon2MemoryKiB,
		argon2Iterations,
		argon2Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword 校验密码是否与 PHC 哈希匹配。
func VerifyPassword(encoded, password string) (bool, error) {
	params, salt, expected, err := decodeHash(encoded)
	if err != nil {
		return false, err
	}
	if len(password) > maxPasswordBytes {
		return false, ErrPasswordTooLong
	}
	computed := argon2.IDKey([]byte(password), salt, params.iterations, params.memory,
		params.parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(computed, expected) == 1, nil
}

func decodeHash(encoded string) (argonParams, []byte, []byte, error) {
	var params argonParams
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return params, nil, nil, ErrInvalidHash
	}

	version, err := parseUint(parts[2], "v=", 32)
	if err != nil || int(version) != argon2.Version {
		return params, nil, nil, ErrIncompatibleVersion
	}

	memory, iterations, parallelism, err := parseParams(parts[3])
	if err != nil {
		return params, nil, nil, err
	}
	params = argonParams{memory: memory, iterations: iterations, parallelism: parallelism}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return params, nil, nil, ErrInvalidHash
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) < minHashLength || len(hash) > maxHashLength {
		return params, nil, nil, ErrInvalidHash
	}
	return params, salt, hash, nil
}

func parseParams(raw string) (uint32, uint32, uint8, error) {
	var memory, iterations uint64
	var parallelism uint64
	for _, item := range strings.Split(raw, ",") {
		switch {
		case strings.HasPrefix(item, "m="):
			value, err := parseUint(item, "m=", 32)
			if err != nil {
				return 0, 0, 0, ErrInvalidHash
			}
			memory = uint64(value)
			if memory < 1024 || memory > maxHashMemoryKiB {
				return 0, 0, 0, ErrInvalidHash
			}
		case strings.HasPrefix(item, "t="):
			value, err := parseUint(item, "t=", 32)
			if err != nil || value < 1 || value > maxHashIterations {
				return 0, 0, 0, ErrInvalidHash
			}
			iterations = uint64(value)
		case strings.HasPrefix(item, "p="):
			value, err := parseUint(item, "p=", 8)
			if err != nil || value < 1 || value > maxHashParallelism {
				return 0, 0, 0, ErrInvalidHash
			}
			parallelism = uint64(value)
		default:
			return 0, 0, 0, ErrInvalidHash
		}
	}
	if memory == 0 || iterations == 0 || parallelism == 0 {
		return 0, 0, 0, ErrInvalidHash
	}
	return uint32(memory), uint32(iterations), uint8(parallelism), nil
}

func parseUint(raw, prefix string, bitSize int) (uint64, error) {
	if !strings.HasPrefix(raw, prefix) {
		return 0, ErrInvalidHash
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(raw, prefix), 10, bitSize)
	if err != nil {
		return 0, ErrInvalidHash
	}
	return value, nil
}
