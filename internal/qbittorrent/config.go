// Package qbittorrent configures qBittorrent and talks to its Web API. Nothing outside this
// package and the Compose file knows which download client projpira uses.
package qbittorrent

import (
	"archive/tar"
	"bytes"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"regexp"
)

// downloads is the only part of the media folder that the container sees.
const downloads = "/media/downloads"

// qBittorrent fixes these three; its configuration only stores the salt and the key.
const (
	saltBytes      = 16
	keyBytes       = 64
	hashIterations = 100000
)

// plainName matches the user names that need no escaping in the configuration file.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// config is written once; afterwards qBittorrent owns the file and rewrites it.
// MigrationVersion belongs to 5.3: without it, qBittorrent applies the defaults of old versions.
const config = `[Meta]
MigrationVersion=12

[LegalNotice]
Accepted=true

[WebUI]
Enabled=true
Address=*
Port=8080
Username=%s
Password_PBKDF2="@ByteArray(%s)"
LocalHostAuth=true
AuthSubnetWhitelistEnabled=false
MaxAuthenticationFailCount=20
BanDuration=60
ReverseProxySupportEnabled=false
HostHeaderValidation=true
ServerDomains="localhost;127.0.0.1;qbittorrent"
CSRFProtection=true
ClickjackingProtection=true
UseUPnP=false

[Network]
PortForwardingEnabled=false

[AutoRun]
enabled=false
OnTorrentAdded\Enabled=false

[Preferences]
General\Locale=en
Search\SearchEnabled=false
DynDNS\Enabled=false
MailNotification\enabled=false

[RSS]
Session\EnableProcessing=false
AutoDownloader\EnableProcessing=false

[BitTorrent]
TrackerEnabled=false
Session\DiskIOType=SimplePreadPwrite
Session\LSDEnabled=false
Session\QueueingSystemEnabled=false
Session\DefaultSavePath=` + downloads + `
Session\TempPathEnabled=true
Session\TempPath=` + downloads + `/incomplete
Session\DisableAutoTMMByDefault=false
Session\GlobalMaxRatio=1
`

// ConfigArchive returns a tar archive to extract into /config before the first start.
// It holds the login, so it must only travel through a pipe.
func ConfigArchive(username, password string) ([]byte, error) {
	content, err := renderConfig(username, password)
	if err != nil {
		return nil, err
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	directory := tar.Header{Typeflag: tar.TypeDir, Name: "qBittorrent/", Mode: 0o700}
	if err := writer.WriteHeader(&directory); err != nil {
		return nil, err
	}
	file := tar.Header{
		Name: "qBittorrent/qBittorrent.conf",
		Mode: 0o600,
		Size: int64(len(content)),
	}
	if err := writer.WriteHeader(&file); err != nil {
		return nil, err
	}
	if _, err := writer.Write(content); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}

func renderConfig(username, password string) ([]byte, error) {
	if !plainName.MatchString(username) {
		return nil, fmt.Errorf("qBittorrent user name %q: use letters, digits, '.', '_' or '-'",
			username)
	}
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	hash, err := hashPassword(password, salt)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, config, username, hash), nil
}

func hashPassword(password string, salt []byte) (string, error) {
	key, err := pbkdf2.Key(sha512.New, password, salt, hashIterations, keyBytes)
	if err != nil {
		return "", fmt.Errorf("hash the qBittorrent password: %w", err)
	}
	encode := base64.StdEncoding.EncodeToString
	return encode(salt) + ":" + encode(key), nil
}
