package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	serviceA = "service-a.test"
	serviceB = "service-b.test"
)

func main() {
	listenAddress := flag.String("listen", "127.0.0.1:18443", "TLS listen address")
	caOutput := flag.String("ca-out", ".bin/shared-address-ca.pem", "CA certificate output path")
	flag.Parse()

	if err := run(*listenAddress, *caOutput); err != nil {
		log.Fatal(err)
	}
}

func run(listenAddress, caOutput string) error {
	certificate, caPEM, err := newDemoCertificate(time.Now())
	if err != nil {
		return fmt.Errorf("create demo certificate: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(caOutput), 0o755); err != nil {
		return fmt.Errorf("create CA output directory: %w", err)
	}
	if err := os.WriteFile(caOutput, caPEM, 0o644); err != nil {
		return fmt.Errorf("write CA certificate: %w", err)
	}

	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
	}
	listener, err := tls.Listen("tcp", listenAddress, tlsConfig)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", listenAddress, err)
	}
	defer listener.Close()

	handler := http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.TLS == nil {
			http.Error(response, "TLS is required", http.StatusBadRequest)
			return
		}
		response.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(response, "site=%s\nrequested_host=%s\nsni=%s\n", request.TLS.ServerName,
			request.Host, request.TLS.ServerName)
	})
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("shared-address TLS upstream listening on %s for %s and %s", listenAddress, serviceA,
		serviceB)
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func newDemoCertificate(now time.Time) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serialNumber, err := randomSerialNumber()
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serialNumber,
		Subject:               pkix.Name{CommonName: "auto-sni shared-address demo"},
		DNSNames:              []string{serviceA, serviceB},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	privateKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certificate, err := tls.X509KeyPair(certificatePEM, privateKeyPEM)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return certificate, certificatePEM, nil
}

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}
