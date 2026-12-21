package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/sessions"
)

// Build a local three-certificate test chain. Its root is never trusted by
// the production handlers, including when running in the Apple sandbox.
func TestAppleSignedData(t *testing.T) {
	var parent *x509.Certificate
	var key *ecdsa.PrivateKey
	var chain []string
	var hash string
	for i := 0; i < 3; i++ {
		next, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: fmt.Sprint(i)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: i < 2, BasicConstraintsValid: true}
		if i == 0 {
			parent = cert
			key = next
		} else {
			oid := asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
			if i == 2 {
				oid[6] = 11
			}
			cert.ExtraExtensions = []pkix.Extension{{Id: oid, Critical: true, Value: []byte{5, 0}}}
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, parent, &next.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			hash = fmt.Sprintf("%x", sha256.Sum256(der))
		}
		chain = append([]string{base64.StdEncoding.EncodeToString(der)}, chain...)
		parent = cert
		key = next
	}
	encode := base64.RawURLEncoding.EncodeToString
	header, _ := json.Marshal(map[string]any{"alg": "ES256", "x5c": chain})
	sign := func(fields map[string]any) string {
		t.Helper()
		fields["signedDate"] = time.Now().UnixMilli()
		payload, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		data := encode(header) + "." + encode(payload)
		digest := sha256.Sum256([]byte(data))
		r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return data + "." + encode(sig)
	}
	raw := sign(map[string]any{"bundleId": appleBundle})
	var got appleTransaction
	if !verifyAppleJWS(raw, &got, hash) || got.BundleID != appleBundle {
		t.Fatal("valid test chain rejected")
	}
	if verifyAppleJWS(raw, &got, appleRootG3) {
		t.Fatal("accepted non-Apple root")
	}
	if verifyAppleJWS(raw+"A", &got, hash) {
		t.Fatal("accepted invalid signature")
	}
	fields := map[string]any{"bundleId": appleBundle, "environment": "Sandbox", "originalTransactionId": "1"}
	info := sign(fields)
	renewal := sign(map[string]any{"originalTransactionId": "1", "environment": "Sandbox", "gracePeriodExpiresDate": 12345})
	body := map[string]any{"bundleId": appleBundle, "environment": "Sandbox", "signedTransactionInfo": info, "signedRenewalInfo": renewal, "status": 4}
	notice := func() string { return sign(map[string]any{"data": body}) }
	if tx, ok := appleNotification(notice(), "Sandbox", hash); !ok || tx.ExpiresDate != 12345 {
		t.Fatal("signed grace date not used")
	}
	if _, ok := appleNotification(notice(), "Production", hash); ok {
		t.Fatal("accepted sandbox event")
	}
	body["signedRenewalInfo"] = raw
	if _, ok := appleNotification(notice(), "Sandbox", hash); ok {
		t.Fatal("accepted mismatched renewal")
	}
	body["status"] = 1
	body["signedTransactionInfo"] = info + "A"
	if _, ok := appleNotification(notice(), "Sandbox", hash); ok {
		t.Fatal("accepted invalid nested transaction")
	}
}

func TestAppleAccessLifecycle(t *testing.T) {
	ctx := context.Background()
	m := newTestStore(t)
	config := *m.cfg
	config.AppleEnvironment = "Sandbox"
	store := *m
	store.cfg = &config
	m = &store
	srv := Server{Store: m, CookieStore: sessions.NewCookieStore([]byte("test")), PolarWebhookSecret: "configured"}
	const did = "did:plc:buyer"
	token, err := srv.encodeSessionToken(did, "test", "buyer.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(handle func(http.ResponseWriter, *http.Request), status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handle(w, r)
		if w.Code != status {
			t.Fatalf("%d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	var account struct{ AppAccountToken string }
	if err := json.Unmarshal([]byte(request(srv.APIAppleAccount, 200)), &account); err != nil {
		t.Fatal(err)
	}
	if account.AppAccountToken == "" || !strings.Contains(request(srv.APIAppleAccount, 200), account.AppAccountToken) {
		t.Fatal("unstable account token")
	}
	request(srv.APIAppleTransaction, 400)
	request(srv.APIAppleNotification, 400)
	now := time.Now()
	txn := appleTransaction{Environment: "Sandbox", BundleID: appleBundle, ProductID: appleMonthly, TransactionID: "1", OriginalTransactionID: "1", AppAccountToken: account.AppAccountToken, PurchaseDate: now.Add(-time.Hour).UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli(), SignedDate: now.UnixMilli(), Type: "Auto-Renewable Subscription", InAppOwnershipType: "PURCHASED"}
	record := func(user string, tx appleTransaction, want bool) {
		t.Helper()
		ok, err := m.recordApple(ctx, user, tx)
		if err != nil || ok != want {
			t.Fatalf("accepted=%v wanted %v err=%v", ok, want, err)
		}
	}
	access := func(want bool) {
		t.Helper()
		active, err := srv.isSupporter(ctx, did)
		if err != nil || active != want {
			t.Fatal("entitlement", active, err)
		}
		badges, err := m.SupporterDIDs(ctx, []string{did})
		if err != nil || badges[did] != want {
			t.Fatal("badge", badges, err)
		}
	}
	record("did:plc:someoneelse", txn, false)
	for _, field := range []string{"env", "bundle", "product", "ownership"} {
		bad := txn
		switch field {
		case "env":
			bad.Environment = "Production"
		case "bundle":
			bad.BundleID = "other"
		case "product":
			bad.ProductID = "unknown"
		case "ownership":
			bad.InAppOwnershipType = "FAMILY_SHARED"
		}
		record(did, bad, false)
	}
	access(false)
	expired := txn
	expired.ExpiresDate = now.Add(-time.Minute).UnixMilli()
	expired.SignedDate -= 10000
	record(did, expired, true)
	access(false)
	record(did, txn, true)
	record("", txn, true)
	access(true)
	config.AppleEnvironment = "Production"
	access(false)
	config.AppleEnvironment = "Sandbox"
	request(srv.APIAppleAccount, 409)
	request(srv.APISupporterCheckout, 409)
	if err := srv.endSupporterForDeletion(ctx, did, false); err != nil {
		t.Fatal(err)
	}
	renewal := txn
	renewal.TransactionID = "2"
	renewal.ProductID = appleYearly
	renewal.PurchaseDate = now.UnixMilli()
	renewal.SignedDate += 1000
	record("", renewal, true)
	refund := renewal
	refund.RevocationDate = now.UnixMilli()
	refund.SignedDate += 1000
	record("", refund, true)
	record(did, renewal, true)
	record("", txn, true)
	access(false)
	if err := m.DeleteUserData(ctx, did, ""); err != nil {
		t.Fatal(err)
	}
	record("", renewal, false)
	access(false)
	if err := m.UpsertPolarSubscription(ctx, PolarSubscription{DID: did, SubscriptionID: "other", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	request(srv.APIAppleAccount, 409)
	access(true)
}
