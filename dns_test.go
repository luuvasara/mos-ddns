package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The stand-in for OpenDNS: DNS over TLS, one A record for whatever is asked.
func TestAskDNS(t *testing.T) {
	// httptest's certificate, which is for example.com.
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	defer cert.Close()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for {
					var n uint16
					if binary.Read(c, binary.BigEndian, &n) != nil {
						return
					}
					q := make([]byte, n)
					if _, err := io.ReadFull(c, q); err != nil {
						return
					}
					end := 12
					for q[end] != 0 {
						end += int(q[end]) + 1
					}
					end += 5 // the root, type and class
					a := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, q[12:end]...)
					a = append(a, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 8, 8, 4, 4)
					if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...)); err != nil {
						return
					}
				}
			}()
		}
	}()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	oldServer, oldTLS := dnsServer4, dnsTLS
	dnsServer4, dnsTLS = l.Addr().(*net.TCPAddr).String(), &tls.Config{ServerName: "example.com", RootCAs: roots}
	defer func() { dnsServer4, dnsTLS = oldServer, oldTLS }()
	ip, from, err := ask(context.Background(), []string{"dns"}, false)
	if err != nil || ip.String() != "8.8.4.4" || from != "example.com" {
		t.Errorf("%s %s %v", ip, from, err)
	}
}
