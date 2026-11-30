package runtime

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeploymentGatewayURL(t *testing.T) {
	for _, tc := range []struct {
		url   string
		valid bool
	}{
		{"https://gateway.test/corgi/", true},
		{"http://127.0.0.1:1234/corgi", true},
		{"http://[::1]:1234", true},
		{"http://gateway.test/corgi", false},
		{"https://user:password@gateway.test/corgi", false},
		{"https://gateway.test/corgi?", false},
		{"https://gateway.test/corgi#fragment", false},
	} {
		_, err := NewDeploymentNodeClient(tc.url, "node-1", "fixture-token", "")
		if (err == nil) != tc.valid {
			t.Errorf("URL validity = %t for %q", err == nil, tc.url)
		}
	}
}

func TestDeploymentTrustsPrivateCAForGatewayOnly(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "node deployment test CA"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Minute), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, public, private)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "gateway-ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	node, err := NewDeploymentNodeClient("https://gateway.test/corgi", "node-1", "fixture-token", file)
	if err != nil {
		t.Fatal(err)
	}
	transport := node.client.Transport.(*http.Transport)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: transport.TLSClientConfig.RootCAs, CurrentTime: now}); err != nil {
		t.Fatalf("configured Gateway CA was not trusted: %v", err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{CurrentTime: now}); err == nil {
		t.Fatal("Gateway CA leaked into system trust")
	}
	if err := os.WriteFile(file, []byte("invalid pem"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDeploymentNodeClient("https://gateway.test/corgi", "node-1", "fixture-token", file); err == nil {
		t.Fatal("invalid Gateway CA was accepted")
	}
}
