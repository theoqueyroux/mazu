package qbittorrent

import (
	"encoding/base64"
	"testing"
)

// A wrong hash locks everyone out. qBittorrent 5.3.1 accepted a login with this one.
func TestHashPassword(t *testing.T) {
	salt, err := base64.StdEncoding.DecodeString("o+PnihxMuBUBHxZgKwGsjg==")
	if err != nil {
		t.Fatal(err)
	}
	got, err := hashPassword(`s3cret "pw;x`, salt)
	if err != nil {
		t.Fatal(err)
	}
	const want = "o+PnihxMuBUBHxZgKwGsjg==:q69cmvrZm3xD6YQgIsLSgi8PcDzBJvJWas0/gfoICzz" +
		"Cn6DI+K9s6e4Q3iDAIqEv81VjaBZTEUQOEX1Mlkr54w=="
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
