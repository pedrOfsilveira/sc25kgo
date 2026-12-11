package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// shopFixture: PEDRO (id 1, 115 XP) and ANA (no XP yet).
func shopFixture(t *testing.T) (*Store, int) {
	t.Helper()
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Setup(ctx, "pedro", "secret1"); err != nil {
		t.Fatal(err)
	}
	ana, err := s.CreateUser(ctx, "ana", "secret2", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted}); err != nil {
		t.Fatal(err)
	}
	return s, ana.ID
}

func TestShopBuyFlow(t *testing.T) {
	s, ana := shopFixture(t)
	ctx := context.Background()

	// Ana lists a reward for Pedro.
	offer, err := s.CreateOffer(ctx, ana, 1, "  pizza   night ", 100)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Title != "PIZZA NIGHT" || offer.Creator.Name != "ANA" || offer.Recipient.ID != 1 || offer.PurchasedAt != nil {
		t.Errorf("offer = %+v", offer)
	}

	shop, _ := s.GetShop(ctx, 1)
	if len(shop.ForMe) != 1 || len(shop.Mine) != 0 || shop.Wallet.Balance != 115 {
		t.Fatalf("pedro's shop = %+v", shop)
	}
	if len(shop.Players) != 1 || shop.Players[0].Name != "ANA" {
		t.Errorf("players = %+v (must not include yourself)", shop.Players)
	}

	// Ana can't buy her own listing; Pedro can.
	if _, _, err := s.BuyOffer(ctx, ana, offer.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("creator buying = %v, want ErrNotFound", err)
	}
	bought, w, err := s.BuyOffer(ctx, 1, offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bought.PurchasedAt == nil || w.Balance != 15 || w.Spent != 100 || w.Earned != 115 {
		t.Errorf("after buying: offer = %+v, wallet = %+v", bought, w)
	}
	var ve *ValidationError
	if _, _, err := s.BuyOffer(ctx, 1, offer.ID); !errors.As(err, &ve) {
		t.Errorf("buying twice = %v, want ValidationError", err)
	}

	// Spending doesn't touch lifetime XP (ranking).
	if p, _ := s.GetProfile(ctx, 1); p.XP != 115 {
		t.Errorf("lifetime xp = %d, want 115", p.XP)
	}
	if err := s.DeleteOffer(ctx, ana, offer.ID); !errors.As(err, &ve) {
		t.Errorf("deleting a bought offer = %v, want ValidationError", err)
	}
}

func TestShopRules(t *testing.T) {
	s, ana := shopFixture(t)
	ctx := context.Background()
	var ve *ValidationError

	bad := []struct {
		creator, recipient int
		title              string
		price              int
	}{
		{1, 1, "self", 10},
		{1, ana, "", 10},
		{1, ana, "free", 0},
		{1, ana, "too much", 100000},
		{1, 999, "ghost", 10},
	}
	for _, c := range bad {
		if _, err := s.CreateOffer(ctx, c.creator, c.recipient, c.title, c.price); !errors.As(err, &ve) {
			t.Errorf("CreateOffer(%+v) = %v, want ValidationError", c, err)
		}
	}

	// Not enough XP: Ana has none.
	expensive, _ := s.CreateOffer(ctx, 1, ana, "new shoes", 500)
	if _, _, err := s.BuyOffer(ctx, ana, expensive.ID); !errors.As(err, &ve) {
		t.Errorf("buying without XP = %v, want ValidationError", err)
	}

	// Only the creator deletes, and only while for sale.
	if err := s.DeleteOffer(ctx, ana, expensive.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("recipient deleting = %v, want ErrNotFound", err)
	}
	if err := s.DeleteOffer(ctx, 1, expensive.ID); err != nil {
		t.Errorf("creator deleting = %v", err)
	}
	if shop, _ := s.GetShop(ctx, ana); len(shop.ForMe) != 0 {
		t.Errorf("deleted offer still listed: %+v", shop.ForMe)
	}
}

func TestSetupCodeIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "code.db")
	ctx := context.Background()
	gen := func() string { return "AAAA-BBBB" }

	s, _ := Open(ctx, path)
	code, err := s.SetupCode(ctx, gen)
	if err != nil || code != "AAAA-BBBB" {
		t.Fatalf("first code = %q %v", code, err)
	}
	s.Close()

	s, _ = Open(ctx, path) // a restart
	defer s.Close()
	if code, _ := s.SetupCode(ctx, func() string { return "CCCC-DDDD" }); code != "AAAA-BBBB" {
		t.Errorf("code after restart = %q, want the stored AAAA-BBBB", code)
	}
	if _, err := s.Setup(ctx, "pedro", "secret1"); err != nil {
		t.Fatal(err)
	}
	if code, _ := s.SetupCode(ctx, func() string { return "EEEE-FFFF" }); code != "EEEE-FFFF" {
		t.Errorf("setup must clear the stored code, got %q", code)
	}
}
