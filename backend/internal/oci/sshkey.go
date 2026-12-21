package oci

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// SSHKeyPair holds an OpenSSH-formatted public key and PEM-encoded OpenSSH private key.
type SSHKeyPair struct {
	PublicKey     string `json:"public_key"`
	PrivateKeyPEM string `json:"private_key_pem"`
}

// GenerateEd25519KeyPair generates a new Ed25519 SSH key pair suitable for OCI instance metadata.
func GenerateEd25519KeyPair() (*SSHKeyPair, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ed25519 key: %w", err)
	}

	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("convert ed25519 public key: %w", err)
	}
	authorizedKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))

	pemBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, fmt.Errorf("marshal ed25519 private key: %w", err)
	}
	privatePEM := string(pem.EncodeToMemory(pemBlock))

	return &SSHKeyPair{
		PublicKey:     authorizedKey,
		PrivateKeyPEM: privatePEM,
	}, nil
}
