package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	appleMonthly = "is.currents.app.pro.monthly"
	appleYearly  = "is.currents.app.pro.yearly"
	appleBundle  = "is.currents.app"
	// SHA-256 of https://www.apple.com/certificateauthority/AppleRootCA-G3.cer
	appleRootG3 = "63343abfb89a6a03ebb57e9b3f5fa7be7c4f5c756f3017b3a8c488c3653e9179"
)

// Verify Apple's compact JWS offline. Only the pinned G3 root is trusted,
// never an arbitrary root included in x5c. Check the App Store signing and
// WWDR intermediate extensions required by Apple's SignedDataVerifier.
func verifyAppleJWS(raw string, out any, rootHash string) bool {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return false
	}
	var header struct {
		Alg  string
		X5c  []string
		Crit []string
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(b, &header) != nil || header.Alg != "ES256" || len(header.Crit) > 0 || len(header.X5c) != 3 {
		return false
	}
	var certs [3]*x509.Certificate
	for i, s := range header.X5c {
		der, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return false
		}
		if i == 2 && fmt.Sprintf("%x", sha256.Sum256(der)) != rootHash {
			return false
		}
		certs[i], err = x509.ParseCertificate(der)
		if err != nil {
			return false
		}
	}
	for i, oid := range []string{"1.2.840.113635.100.6.11.1", "1.2.840.113635.100.6.2.1"} {
		c := certs[i]
		found := false
		for _, ext := range c.Extensions {
			if ext.Id.String() == oid {
				found = true
			}
		}
		if !found {
			return false
		}
		for _, unhandled := range c.UnhandledCriticalExtensions {
			if unhandled.String() != oid {
				return false
			}
		}
		c.UnhandledCriticalExtensions = nil
	}
	key, ok := certs[0].PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() || certs[0].IsCA {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var stamp struct{ SignedDate int64 }
	if err != nil || json.Unmarshal(payload, &stamp) != nil || stamp.SignedDate <= 0 || stamp.SignedDate > time.Now().Add(5*time.Minute).UnixMilli() {
		return false
	}
	roots, inter := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(certs[2])
	inter.AddCert(certs[1])
	chains, err := certs[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, CurrentTime: time.UnixMilli(stamp.SignedDate)})
	return err == nil && len(chains[0]) == 3 && json.Unmarshal(payload, out) == nil
}

type appleTransaction struct {
	BundleID              string
	Environment           string
	ProductID             string
	OriginalTransactionID string
	TransactionID         string
	AppAccountToken       string
	Type                  string
	InAppOwnershipType    string
	PurchaseDate          int64
	ExpiresDate           int64
	SignedDate            int64
	RevocationDate        int64
	IsUpgraded            bool
}

func (t appleTransaction) valid(env string) bool {
	token, err := uuid.Parse(t.AppAccountToken)
	return err == nil && token != uuid.Nil && t.BundleID == appleBundle && t.Environment == env && env != "" &&
		(t.ProductID == appleMonthly || t.ProductID == appleYearly) && t.Type == "Auto-Renewable Subscription" && t.InAppOwnershipType == "PURCHASED" &&
		t.OriginalTransactionID != "" && t.TransactionID != "" && t.PurchaseDate > 0 && t.ExpiresDate > t.PurchaseDate && t.SignedDate > 0
}

// Authorize the token against the session for device requests. Notifications
// may only update an existing token. Deletion drops the token and its history.
func (m *PgStore) recordApple(ctx context.Context, did string, t appleTransaction) (bool, error) {
	if !t.valid(m.cfg.AppleEnvironment) {
		return false, nil
	}
	result, err := m.pool.Exec(ctx, `
        INSERT INTO apple_subscription AS a
            (environment, original_id, token, product_id, transaction_id, purchased_at, expires_at, revoked, signed_at)
        SELECT $1, $2, token, $4, $5, $6, $7, $8, $9
        FROM apple_account WHERE token=$3 AND ($10='' OR did=$10)
        ON CONFLICT (environment, original_id) DO UPDATE SET
            product_id=excluded.product_id, transaction_id=excluded.transaction_id, purchased_at=excluded.purchased_at,
            expires_at=excluded.expires_at, revoked=excluded.revoked, signed_at=excluded.signed_at
        WHERE a.token=excluded.token AND (excluded.purchased_at>a.purchased_at OR
              (excluded.transaction_id=a.transaction_id AND excluded.signed_at>a.signed_at))`,
		t.Environment, t.OriginalTransactionID, t.AppAccountToken, t.ProductID, t.TransactionID,
		time.UnixMilli(t.PurchaseDate), time.UnixMilli(t.ExpiresDate), t.RevocationDate > 0 || t.IsUpgraded, time.UnixMilli(t.SignedDate), did)
	if err != nil || result.RowsAffected() > 0 {
		return err == nil, err
	}
	// Duplicate or out-of-order delivery for the same purchaser is harmless.
	var owned bool
	err = m.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM apple_subscription JOIN apple_account USING(token)
 WHERE environment=$1 AND original_id=$2 AND token=$3 AND ($4='' OR did=$4))`, t.Environment, t.OriginalTransactionID, t.AppAccountToken, did).Scan(&owned)
	return owned, err
}

func (s *Server) APIAppleAccount(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	ctx := r.Context()
	unlock, ok := s.lockRepositoryRequest(w, r, did.String())
	if !ok {
		return
	}
	defer unlock()
	if user, _, _ := s.currentSessionDID(r); user == nil {
		http.Error(w, "session expired", 401)
		return
	}
	if active, err := s.Store.HasSupporterSubscription(ctx, did.String()); err != nil {
		http.Error(w, "status unavailable", 503)
		return
	} else if active {
		http.Error(w, "already subscribed", 409)
		return
	}
	var token string
	err := s.Store.pool.QueryRow(ctx, `INSERT INTO apple_account(did) VALUES($1)
 ON CONFLICT(did) DO UPDATE SET did=excluded.did RETURNING token::text`, did.String()).Scan(&token)
	if err != nil {
		http.Error(w, "purchase unavailable", 503)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"appAccountToken": token})
}

func (s *Server) APIAppleTransaction(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	var body struct{ SignedTransactionInfo string }
	var t appleTransaction
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&body) != nil || !verifyAppleJWS(body.SignedTransactionInfo, &t, appleRootG3) || !t.valid(s.Store.cfg.AppleEnvironment) {
		http.Error(w, "invalid Apple transaction", 400)
		return
	}
	ok, err := s.Store.recordApple(r.Context(), did.String(), t)
	if err != nil {
		http.Error(w, "retry later", 503)
		return
	}
	if !ok {
		http.Error(w, "purchase belongs to a different account", 409)
		return
	}
	w.WriteHeader(204)
}

func appleNotification(raw, env, root string) (appleTransaction, bool) {
	var notice struct {
		SignedDate int64
		Data       struct {
			Environment, BundleID, SignedTransactionInfo, SignedRenewalInfo string
			AppAppleID                                                      int64
			Status                                                          int
		}
	}
	var t appleTransaction
	d := &notice.Data
	if !verifyAppleJWS(raw, &notice, root) || d.BundleID != appleBundle || d.Environment != env ||
		(env == "Production" && strconv.FormatInt(d.AppAppleID, 10) != os.Getenv("APPLE_APP_ID")) {
		return t, false
	}
	// TEST and other informational messages have no transaction.
	if d.SignedTransactionInfo == "" {
		return t, true
	}
	if !verifyAppleJWS(d.SignedTransactionInfo, &t, root) || t.Environment != env || t.BundleID != appleBundle {
		return t, false
	}
	// Status 4 is billing grace. Only Apple's signed renewal date can extend access.
	if d.Status == 4 {
		var renewal struct {
			OriginalTransactionID, Environment string
			GracePeriodExpiresDate             int64
		}
		if !verifyAppleJWS(d.SignedRenewalInfo, &renewal, root) || renewal.OriginalTransactionID != t.OriginalTransactionID || renewal.Environment != env {
			return t, false
		}
		t.ExpiresDate = max(t.ExpiresDate, renewal.GracePeriodExpiresDate)
	}
	t.SignedDate = max(t.SignedDate, notice.SignedDate)
	return t, true
}

func (s *Server) APIAppleNotification(w http.ResponseWriter, r *http.Request) {
	var body struct{ SignedPayload string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	env := s.Store.cfg.AppleEnvironment
	t, ok := appleNotification(body.SignedPayload, env, appleRootG3)
	if !ok {
		http.Error(w, "invalid notification", 400)
		return
	}
	if t.valid(env) {
		if _, err := s.Store.recordApple(r.Context(), "", t); err != nil {
			http.Error(w, "retry later", 503)
			return
		}
	}
	w.WriteHeader(200)
}
