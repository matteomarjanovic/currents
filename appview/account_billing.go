package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"time"

	"github.com/polarsource/polar-go/models/apierrors"
	"github.com/polarsource/polar-go/models/operations"
)

var errConfirmCancellation = errors.New("confirm loss of remaining Supporter access")

// Caller holds the repository lock. Re-read Polar on retry: a timed-out
// revocation may already have succeeded. Never delete a whole Polar customer.
func (s *Server) endSupporterForDeletion(ctx context.Context, did string, confirmed bool) error {
	known, err := s.Store.HasSupporterSubscription(ctx, did)
	if err != nil {
		return err
	}
	if known && !confirmed {
		return errConfirmCancellation
	}
	if s.Polar == nil || !s.AllowPolarRevocation || len(s.SupporterProducts) == 0 {
		if known {
			return errors.New("subscription cancellation unavailable")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	for attempt := 0; ; attempt++ {
		err = s.cancelSupporterPlans(ctx, did, confirmed)
		if err == nil || attempt == 2 {
			return err
		}
		var api *apierrors.APIError
		var network net.Error
		if !errors.As(err, &network) && !(errors.As(err, &api) && (api.StatusCode == 429 || api.StatusCode >= 500)) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second << attempt):
		}
	}
}

func (s *Server) cancelSupporterPlans(ctx context.Context, did string, confirmed bool) error {
	customer := operations.CreateExternalCustomerIDFilterStr(did)
	var ids []string
	seen := []string{}
	for page := int64(1); ; page++ {
		res, err := s.Polar.Subscriptions.List(ctx, operations.SubscriptionsListRequest{ExternalCustomerID: &customer, Page: &page, Limit: int64ptr(100)})
		if err != nil {
			return err
		}
		if res.ListResourceSubscription == nil || res.ListResourceSubscription.Items == nil {
			return errors.New("missing Polar subscription list")
		}
		for _, sub := range res.ListResourceSubscription.Items {
			if sub.Customer.ExternalID == nil || *sub.Customer.ExternalID != did || sub.ID == "" {
				return errors.New("unexpected Polar customer")
			}
			if !slices.Contains(s.SupporterProducts, sub.ProductID) {
				continue
			}
			seen = append(seen, sub.ID)
			switch sub.Status {
			case "active", "trialing", "past_due":
				ids = append(ids, sub.ID)
			case "canceled", "incomplete_expired", "unpaid":
			default:
				return errors.New("unconfirmed Polar status")
			}
		}
		if page >= res.ListResourceSubscription.Pagination.MaxPage {
			break
		}
	}
	// Fail closed on an missing subscriptions or environment mismatch.
	var missing bool
	if err := s.Store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM polar_subscription WHERE did=$1 AND status IN ('active','trialing','past_due') AND NOT(subscription_id=ANY($2)))`, did, seen).Scan(&missing); err != nil {
		return err
	}
	if missing {
		return errors.New("cannot verify local subscription with Polar")
	}
	if len(ids) > 0 && !confirmed {
		return errConfirmCancellation
	}
	for _, id := range ids {
		res, err := s.Polar.Subscriptions.Revoke(ctx, id)
		if err != nil {
			return err
		}
		if res.Subscription == nil || res.Subscription.ID != id || res.Subscription.Status != "canceled" {
			return errors.New("Polar did not confirm cancellation")
		}
	}
	return nil
}
