// Package apple verifies signed records (JWS) from StoreKit and the App Store.
package apple

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

//go:embed AppleRootCA-G3.cer
var appleRootG3 []byte

// Marker extensions Apple puts on App Store signing certificates.
var (
	oidLeaf         = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	oidIntermediate = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

// ErrInvalid wraps every verification failure. Callers map it to
// protocol.CodeInvalidProof; the wrapped detail is for logs only.
var ErrInvalid = errors.New("invalid signed record")

// Verifier checks records for one app in the given environments.
type Verifier struct {
	roots    *x509.CertPool
	bundleID string
	envs     map[Environment]bool
	now      func() time.Time
}

// NewVerifier trusts only Apple Root CA G3, embedded in the binary.
func NewVerifier(bundleID string, envs ...Environment) (*Verifier, error) {
	root, err := x509.ParseCertificate(appleRootG3)
	if err != nil {
		return nil, fmt.Errorf("parse embedded Apple root: %w", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	return newVerifier(pool, bundleID, envs...), nil
}

// newVerifier lets tests substitute their own root.
func newVerifier(roots *x509.CertPool, bundleID string, envs ...Environment) *Verifier {
	v := &Verifier{roots: roots, bundleID: bundleID, envs: map[Environment]bool{}, now: time.Now}
	for _, e := range envs {
		v.envs[e] = true
	}
	return v
}

// AppTransaction verifies the JWS from StoreKit's AppTransaction.shared.
func (v *Verifier) AppTransaction(jws string) (*AppTransaction, error) {
	var t AppTransaction
	if err := v.verify(jws, &t); err != nil {
		return nil, err
	}
	if err := v.check(t.BundleID, t.Environment); err != nil {
		return nil, err
	}
	if t.AppTransactionID == "" {
		return nil, fmt.Errorf("%w: no appTransactionId", ErrInvalid)
	}
	return &t, nil
}

// Transaction verifies the JWS of one StoreKit transaction.
func (v *Verifier) Transaction(jws string) (*Transaction, error) {
	var t Transaction
	if err := v.verify(jws, &t); err != nil {
		return nil, err
	}
	if err := v.check(t.BundleID, t.Environment); err != nil {
		return nil, err
	}
	if t.OriginalTransactionID == "" || t.ProductID == "" {
		return nil, fmt.Errorf("%w: missing transaction ids", ErrInvalid)
	}
	return &t, nil
}

func (v *Verifier) check(bundleID string, env Environment) error {
	if bundleID != v.bundleID {
		return fmt.Errorf("%w: bundle %q", ErrInvalid, bundleID)
	}
	if !v.envs[env] {
		return fmt.Errorf("%w: environment %q not accepted", ErrInvalid, env)
	}
	return nil
}

type jwsHeader struct {
	Alg string   `json:"alg"`
	X5C []string `json:"x5c"`
}

// verify checks the signature and certificate chain, then decodes the
// payload into dst. It does not look at the payload's contents.
func (v *Verifier) verify(jws string, dst any) error {
	parts := strings.Split(jws, ".")
	if len(parts) != 3 {
		return fmt.Errorf("%w: not a JWS", ErrInvalid)
	}
	b64 := base64.RawURLEncoding

	rawHeader, err := b64.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("%w: header: %v", ErrInvalid, err)
	}
	var h jwsHeader
	if err := json.Unmarshal(rawHeader, &h); err != nil {
		return fmt.Errorf("%w: header: %v", ErrInvalid, err)
	}
	if h.Alg != "ES256" {
		return fmt.Errorf("%w: alg %q", ErrInvalid, h.Alg)
	}
	if len(h.X5C) != 3 {
		return fmt.Errorf("%w: want 3 certificates, got %d", ErrInvalid, len(h.X5C))
	}

	certs := make([]*x509.Certificate, len(h.X5C))
	for i, s := range h.X5C {
		der, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return fmt.Errorf("%w: certificate %d: %v", ErrInvalid, i, err)
		}
		if certs[i], err = x509.ParseCertificate(der); err != nil {
			return fmt.Errorf("%w: certificate %d: %v", ErrInvalid, i, err)
		}
	}
	leaf, inter := certs[0], certs[1]
	// certs[2], the root they sent, is ignored: only our own root is trusted.

	if !hasExt(leaf, oidLeaf) || !hasExt(inter, oidIntermediate) {
		return fmt.Errorf("%w: not an App Store certificate", ErrInvalid)
	}
	intermediates := x509.NewCertPool()
	intermediates.AddCert(inter)
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:         v.roots,
		Intermediates: intermediates,
		CurrentTime:   v.now(),
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		return fmt.Errorf("%w: chain: %v", ErrInvalid, err)
	}

	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return fmt.Errorf("%w: leaf key is not ECDSA", ErrInvalid)
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return fmt.Errorf("%w: signature encoding", ErrInvalid)
	}
	// JWS signatures are r||s, 32 bytes each, not ASN.1.
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return fmt.Errorf("%w: bad signature", ErrInvalid)
	}

	payload, err := b64.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		return fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	return nil
}

func hasExt(c *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, e := range c.Extensions {
		if e.Id.Equal(oid) {
			return true
		}
	}
	return false
}
