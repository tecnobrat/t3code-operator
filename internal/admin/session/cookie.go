// Package session handles authenticated cookies for the two admin interfaces.
package session

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type Grant struct {
	Host    string
	User    string
	Expires time.Time
}

type Cookies struct {
	cipher cipher.AEAD
	scope  string
}

func New(key []byte, scope string) (*Cookies, error) {
	if len(key) != 32 {
		return nil, errors.New("session key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Cookies{cipher: aead, scope: scope}, nil
}

func (c *Cookies) Set(w http.ResponseWriter, name, path string, value any, expires time.Time) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// #nosec G407 -- NewGCMWithRandomNonce generates the nonce internally and requires a nil nonce here.
	sealed := c.cipher.Seal(nil, nil, data, []byte(c.scope+"\x00"+name))
	enc := base64.RawURLEncoding.EncodeToString(sealed)
	if len(enc) > 3800 {
		return errors.New("session exceeds cookie size limit")
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: enc, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Path: path, Expires: expires})
	return nil
}

func (c *Cookies) Read(r *http.Request, name string, dst any) bool {
	cookie, err := r.Cookie(name)
	if err != nil {
		return false
	}
	data, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return false
	}
	plain, err := c.cipher.Open(nil, nil, data, []byte(c.scope+"\x00"+name))
	return err == nil && json.Unmarshal(plain, dst) == nil
}
