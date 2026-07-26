package main

import (
	"crypto/x509"
	"testing"
	"time"
)

func TestNewDemoCertificate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.July, 26, 0, 0, 0, 0, time.UTC)
	certificate, certificatePEM, err := newDemoCertificate(now)
	if err != nil {
		t.Fatalf("newDemoCertificate() error = %v", err)
	}
	if len(certificate.Certificate) != 1 {
		t.Fatalf("certificate chain length = %d, want 1", len(certificate.Certificate))
	}

	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificatePEM) {
		t.Fatal("AppendCertsFromPEM() rejected the generated certificate")
	}

	tests := []struct {
		name       string
		serverName string
		wantError  bool
	}{
		{
			name:       "service A",
			serverName: serviceA,
		},
		{
			name:       "service B",
			serverName: serviceB,
		},
		{
			name:       "unknown service",
			serverName: "unknown.test",
			wantError:  true,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			_, err := leaf.Verify(x509.VerifyOptions{
				DNSName:     test.serverName,
				Roots:       roots,
				CurrentTime: now,
				KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			if test.wantError && err == nil {
				t.Fatalf("Verify(%q) succeeded, want error", test.serverName)
			}
			if !test.wantError && err != nil {
				t.Fatalf("Verify(%q) error = %v", test.serverName, err)
			}
		})
	}
}
