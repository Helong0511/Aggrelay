package telegram

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
)

type tokenCipher struct {
	gcm cipher.AEAD
}

func newTokenCipher(master string) (*tokenCipher, error) {
	if len(master) < 32 {
		return nil, fmt.Errorf("Telegram 配置加密主密钥至少 32 字节")
	}
	sum := sha256.Sum256([]byte("aggrelay-telegram-token-v1|" + master))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("构造 Telegram 加密器失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("构造 Telegram GCM 失败: %w", err)
	}
	return &tokenCipher{gcm: gcm}, nil
}

func (c *tokenCipher) encrypt(plain string) ([]byte, error) {
	if plain == "" {
		return nil, nil
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("生成 Telegram 密钥随机数失败: %w", err)
	}
	return c.gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (c *tokenCipher) decrypt(blob []byte) (string, error) {
	if len(blob) == 0 {
		return "", nil
	}
	if len(blob) <= c.gcm.NonceSize() {
		return "", fmt.Errorf("Telegram 令牌密文不完整")
	}
	nonce, payload := blob[:c.gcm.NonceSize()], blob[c.gcm.NonceSize():]
	plain, err := c.gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return "", fmt.Errorf("解密 Telegram 令牌失败: %w", err)
	}
	return string(plain), nil
}

func maskToken(token string) string {
	if token == "" {
		return ""
	}
	runes := []rune(token)
	if len(runes) <= 4 {
		return "****"
	}
	return "****" + string(runes[len(runes)-4:])
}
