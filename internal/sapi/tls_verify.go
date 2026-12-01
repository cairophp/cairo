package sapi

import (
	"bytes"
	"crypto"
	_ "crypto/md5" // the digests of peer_fingerprint
	_ "crypto/sha1"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// What a server's certificate must pass in a handshake that Go makes for a
// PHP stream, by the "ssl" options of the stream's context. The rules are
// ext/openssl's (php_openssl_apply_peer_verification_policy): the chain
// (verify_peer), the pinned digest (peer_fingerprint) and the name
// (verify_peer_name) are three checks, and turning one off leaves the
// others on.

// The bits that STREAM_CRYPTO_METHOD_* and STREAM_CRYPTO_PROTO_* name the
// TLS versions with, oldest first.
var tlsProtos = [...]struct {
	bit     int
	version uint16
}{{1 << 3, tls.VersionTLS10}, {1 << 4, tls.VersionTLS11}, {1 << 5, tls.VersionTLS12}, {1 << 6, tls.VersionTLS13}}

func tlsProto(bit int) (uint16, error) {
	for _, p := range tlsProtos {
		if p.bit == bit {
			return p.version, nil
		}
	}
	return 0, fmt.Errorf("%d is no TLS version (STREAM_CRYPTO_PROTO_*)", bit)
}

// versions are the oldest and the newest TLS version of a handshake. What
// allows TLS 1.2 or newer goes no lower, as Go's own default: only an app
// that names an older version alone (tlsv1.0://), or as min_proto_version,
// gets it.
func (o tlsOptions) versions() (lo, hi uint16, err error) {
	for _, p := range tlsProtos {
		if o.Method == 0 || o.Method&p.bit != 0 {
			if lo == 0 {
				lo = p.version
			}
			hi = p.version
		}
	}
	if lo == 0 {
		return 0, 0, fmt.Errorf("crypto method %d names no TLS version", o.Method)
	}
	if o.MaxProto != 0 {
		if hi, err = tlsProto(o.MaxProto); err != nil {
			return 0, 0, err
		}
	}
	if o.MinProto != 0 {
		if lo, err = tlsProto(o.MinProto); err != nil {
			return 0, 0, err
		}
	} else if hi >= tls.VersionTLS12 && lo < tls.VersionTLS12 {
		lo = tls.VersionTLS12
	}
	if lo > hi {
		return 0, 0, errors.New("min_proto_version is newer than max_proto_version")
	}
	return lo, hi, nil
}

// check is the VerifyConnection of a handshake. cs has verified chains when
// Go's own verification ran (config), which was the chain and the name.
func (o tlsOptions) check(cs tls.ConnectionState, name string, roots *x509.CertPool) error {
	if !o.VerifyPeer && !o.VerifyPeerName && o.PeerFingerprint == nil {
		return nil
	}
	if len(cs.PeerCertificates) == 0 {
		return errors.New("the peer sent no certificate")
	}
	leaf := cs.PeerCertificates[0]
	if o.VerifyPeer {
		chains := cs.VerifiedChains
		if chains == nil {
			var err error
			if chains, err = o.chains(cs.PeerCertificates, roots); err != nil {
				return err
			}
		}
		if o.VerifyDepth != nil && !slices.ContainsFunc(chains, func(c []*x509.Certificate) bool { return len(c)-1 <= *o.VerifyDepth }) {
			return errors.New("the peer's certificate chain is longer than verify_depth")
		}
	}
	if o.PeerFingerprint != nil {
		if err := o.pinned(leaf); err != nil {
			return err
		}
	}
	if o.VerifyPeerName && cs.VerifiedChains == nil {
		if name == "" {
			return errors.New("no peer name to verify the certificate for")
		}
		return leaf.VerifyHostname(name)
	}
	return nil
}

// chains verifies the peer's certificates up to an authority. With
// allow_self_signed a certificate that signed itself is its own authority,
// and still has to be valid.
func (o tlsOptions) chains(peer []*x509.Certificate, roots *x509.CertPool) ([][]*x509.Certificate, error) {
	leaf := peer[0]
	inter := x509.NewCertPool()
	for _, c := range peer[1:] {
		inter.AddCert(c)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter})
	if err != nil && o.AllowSelfSigned && bytes.Equal(leaf.RawIssuer, leaf.RawSubject) &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil {
		own := x509.NewCertPool()
		own.AddCert(leaf)
		return leaf.Verify(x509.VerifyOptions{Roots: own})
	}
	return chains, err
}

var (
	digests = map[string]crypto.Hash{
		"md5": crypto.MD5, "sha1": crypto.SHA1, "sha224": crypto.SHA224,
		"sha256": crypto.SHA256, "sha384": crypto.SHA384, "sha512": crypto.SHA512,
	}
	errFingerprint = errors.New("peer_fingerprint is an md5 or sha1 digest in hex, or an array of digests by their algorithm")
)

// pinned compares the certificate with peer_fingerprint: one digest, whose
// length names its algorithm, or one for each algorithm of an array.
func (o tlsOptions) pinned(leaf *x509.Certificate) error {
	want, ok := o.PeerFingerprint.(map[string]any)
	if s, one := o.PeerFingerprint.(string); one {
		algo := map[int]string{32: "md5", 40: "sha1"}[len(s)]
		want, ok = map[string]any{algo: s}, algo != ""
	}
	if !ok || len(want) == 0 {
		return errFingerprint
	}
	for algo, digest := range want {
		h, known := digests[strings.ToLower(algo)]
		s, isString := digest.(string)
		if !known || !isString {
			return errFingerprint
		}
		sum := h.New()
		sum.Write(leaf.Raw)
		if !strings.EqualFold(s, hex.EncodeToString(sum.Sum(nil))) {
			return errors.New("the peer's certificate does not match peer_fingerprint")
		}
	}
	return nil
}
