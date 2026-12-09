package apple

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

const testBundle = "eu.freakcloud.Coyote"

// chain is a fake Apple: root, intermediate and leaf, shaped like the
// App Store's signing chain.
type chain struct {
	roots    *x509.CertPool
	x5c      []string
	key      *ecdsa.PrivateKey // the leaf's key, which signs records
	notAfter time.Time
}

type chainOpts struct {
	noLeafMarker bool
}

func newChain(t *testing.T, opts chainOpts) chain {
	t.Helper()
	notBefore := time.Now().Add(-time.Hour)
	notAfter := time.Now().Add(24 * time.Hour)

	rootKey := newKey(t)
	root := newCert(t, &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}, nil, rootKey, rootKey)

	interKey := newKey(t)
	inter := newCert(t, &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Intermediate"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
		ExtraExtensions:       []pkix.Extension{{Id: oidIntermediate, Value: []byte{5, 0}}},
	}, root, interKey, rootKey)

	leafKey := newKey(t)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "Test Leaf"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	if !opts.noLeafMarker {
		leafTmpl.ExtraExtensions = []pkix.Extension{{Id: oidLeaf, Value: []byte{5, 0}}}
	}
	leaf := newCert(t, leafTmpl, inter, leafKey, interKey)

	roots := x509.NewCertPool()
	roots.AddCert(root)
	enc := base64.StdEncoding
	return chain{
		roots:    roots,
		x5c:      []string{enc.EncodeToString(leaf.Raw), enc.EncodeToString(inter.Raw), enc.EncodeToString(root.Raw)},
		key:      leafKey,
		notAfter: notAfter,
	}
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// newCert issues tmpl for key, signed by parentKey; parent nil means self-signed.
func newCert(t *testing.T, tmpl, parent *x509.Certificate, key, parentKey *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// sign makes a JWS the way the App Store does: ES256, r||s signature.
func (c chain) sign(t *testing.T, payload any) string {
	t.Helper()
	return signWith(t, c.key, jwsHeader{Alg: "ES256", X5C: c.x5c}, payload)
}

func signWith(t *testing.T, key *ecdsa.PrivateKey, h jwsHeader, payload any) string {
	t.Helper()
	enc := base64.RawURLEncoding
	hb, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	signing := enc.EncodeToString(hb) + "." + enc.EncodeToString(pb)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig)
}

func appTx(mut func(m map[string]any)) map[string]any {
	m := map[string]any{
		"bundleId":             testBundle,
		"appTransactionId":     "705000000000001",
		"environment":          "Sandbox",
		"originalPurchaseDate": int64(1796800000000),
		"signedDate":           int64(1796837000000),
	}
	if mut != nil {
		mut(m)
	}
	return m
}

func TestAppTransaction(t *testing.T) {
	good := newChain(t, chainOpts{})
	stranger := newChain(t, chainOpts{})
	unmarked := newChain(t, chainOpts{noLeafMarker: true})

	valid := good.sign(t, appTx(nil))
	other := good.sign(t, appTx(func(m map[string]any) { m["appTransactionId"] = "999" }))
	tampered := strings.Join([]string{
		strings.Split(valid, ".")[0],
		strings.Split(other, ".")[1], // someone else's payload
		strings.Split(valid, ".")[2],
	}, ".")

	tests := []struct {
		name string
		jws  string
		now  time.Time // zero means time.Now
		ok   bool
	}{
		{name: "valid", jws: valid, ok: true},
		{name: "wrong bundle", jws: good.sign(t, appTx(func(m map[string]any) { m["bundleId"] = "eu.freakcloud.coyote" }))},
		{name: "environment not accepted", jws: good.sign(t, appTx(func(m map[string]any) { m["environment"] = "Xcode" }))},
		{name: "missing appTransactionId", jws: good.sign(t, appTx(func(m map[string]any) { delete(m, "appTransactionId") }))},
		{name: "payload changed after signing", jws: tampered},
		{name: "untrusted root", jws: stranger.sign(t, appTx(nil))},
		{name: "leaf without App Store marker", jws: unmarked.sign(t, appTx(nil))},
		{name: "alg none", jws: signWith(t, good.key, jwsHeader{Alg: "none", X5C: good.x5c}, appTx(nil))},
		{name: "one certificate", jws: signWith(t, good.key, jwsHeader{Alg: "ES256", X5C: good.x5c[:1]}, appTx(nil))},
		{name: "signed by another key", jws: signWith(t, newKey(t), jwsHeader{Alg: "ES256", X5C: good.x5c}, appTx(nil))},
		{name: "certificates expired", jws: valid, now: good.notAfter.Add(time.Hour)},
		{name: "garbage", jws: "garbage"},
		{name: "empty", jws: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newVerifier(good.roots, testBundle, Sandbox, Production)
			if !tt.now.IsZero() {
				v.now = func() time.Time { return tt.now }
			}
			got, err := v.AppTransaction(tt.jws)
			if !tt.ok {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("want ErrInvalid, got %v", err)
				}
				t.Logf("rejected: %v", err)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.AppTransactionID != "705000000000001" {
				t.Errorf("AppTransactionID = %q", got.AppTransactionID)
			}
			if got.Environment != Sandbox {
				t.Errorf("Environment = %q", got.Environment)
			}
			if want := time.UnixMilli(1796800000000); !got.OriginalPurchase.Equal(want) {
				t.Errorf("OriginalPurchase = %v, want %v", got.OriginalPurchase, want)
			}
		})
	}
}

func TestTransaction(t *testing.T) {
	c := newChain(t, chainOpts{})
	v := newVerifier(c.roots, testBundle, Sandbox)

	tx := map[string]any{
		"bundleId":              testBundle,
		"environment":           "Sandbox",
		"productId":             "CoyotePro_Yearly",
		"transactionId":         "2000000000000002",
		"originalTransactionId": "2000000000000001",
		"originalPurchaseDate":  int64(1796800000000),
		"expiresDate":           int64(1828336000000),
		"revocationDate":        nil,
		"signedDate":            int64(1796837000000),
	}

	got, err := v.Transaction(c.sign(t, tx))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ProductID != "CoyotePro_Yearly" || got.OriginalTransactionID != "2000000000000001" {
		t.Errorf("ids = %q, %q", got.ProductID, got.OriginalTransactionID)
	}
	if want := time.UnixMilli(1828336000000); !got.Expires.Equal(want) {
		t.Errorf("Expires = %v, want %v", got.Expires, want)
	}
	if !got.Revoked.IsZero() {
		t.Errorf("Revoked = %v, want zero for null", got.Revoked)
	}

	delete(tx, "originalTransactionId")
	if _, err := v.Transaction(c.sign(t, tx)); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing originalTransactionId: want ErrInvalid, got %v", err)
	}
}

func TestNewVerifierParsesEmbeddedRoot(t *testing.T) {
	v, err := NewVerifier(testBundle, Production)
	if err != nil {
		t.Fatal(err)
	}
	// A record from our fake chain must not pass against the real Apple root.
	c := newChain(t, chainOpts{})
	if _, err := v.AppTransaction(c.sign(t, appTx(func(m map[string]any) { m["environment"] = "Production" }))); !errors.Is(err, ErrInvalid) {
		t.Errorf("fake chain accepted by real root: %v", err)
	}
}
