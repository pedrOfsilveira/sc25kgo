package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// The runners' shop: players list rewards for each other and pay for them
// with XP. See migrations/0005_shop.sql.

const (
	maxOfferTitle = 60
	maxOfferPrice = 99_999
)

// PlayerRef is the short form of a player shown on offers.
type PlayerRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Offer is one item listed in the shop.
type Offer struct {
	ID          int       `json:"id"`
	Title       string    `json:"title"`
	Price       int       `json:"price"`
	Creator     PlayerRef `json:"creator"`
	Recipient   PlayerRef `json:"recipient"`
	CreatedAt   string    `json:"createdAt"`
	PurchasedAt *string   `json:"purchasedAt"` // null while for sale
}

// Wallet is a player's XP balance.
type Wallet struct {
	Earned  int `json:"earned"`  // lifetime XP
	Spent   int `json:"spent"`   // XP paid in the shop
	Balance int `json:"balance"` // Earned - Spent
}

// Shop is everything the shop screen shows for one player.
type Shop struct {
	Wallet  Wallet      `json:"wallet"`
	ForMe   []Offer     `json:"forMe"`   // offers I can buy (and bought)
	Mine    []Offer     `json:"mine"`    // offers I created for others
	Players []PlayerRef `json:"players"` // who I can create offers for
}

const offerSelect = `
	SELECT o.id, o.title, o.price, o.created_at, o.purchased_at,
	       c.id, c.name, r.id, r.name
	FROM offers o
	JOIN users c ON c.id = o.creator_id
	JOIN users r ON r.id = o.recipient_id`

func scanOffer(row scanner) (Offer, error) {
	var o Offer
	err := row.Scan(&o.ID, &o.Title, &o.Price, &o.CreatedAt, &o.PurchasedAt,
		&o.Creator.ID, &o.Creator.Name, &o.Recipient.ID, &o.Recipient.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return Offer{}, ErrNotFound
	}
	return o, err
}

func (s *Store) listOffers(ctx context.Context, where string, args ...any) ([]Offer, error) {
	// For sale first, then newest.
	rows, err := s.db.QueryContext(ctx, offerSelect+" WHERE "+where+
		" ORDER BY o.purchased_at IS NOT NULL, COALESCE(o.purchased_at, o.created_at) DESC, o.id DESC", args...)
	if err != nil {
		return nil, fmt.Errorf("list offers: %w", err)
	}
	defer rows.Close()
	out := []Offer{}
	for rows.Next() {
		o, err := scanOffer(rows)
		if err != nil {
			return nil, fmt.Errorf("scan offer: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func wallet(ctx context.Context, q querier, userID int) (Wallet, error) {
	var w Wallet
	err := q.QueryRowContext(ctx, `
		SELECT u.xp,
		       (SELECT COALESCE(SUM(price), 0) FROM offers
		        WHERE recipient_id = u.id AND purchased_at IS NOT NULL)
		FROM users u WHERE u.id = ?`, userID).Scan(&w.Earned, &w.Spent)
	if errors.Is(err, sql.ErrNoRows) {
		return Wallet{}, ErrNotFound
	}
	if err != nil {
		return Wallet{}, fmt.Errorf("wallet: %w", err)
	}
	w.Balance = w.Earned - w.Spent
	return w, nil
}

// GetShop returns the shop screen for userID.
func (s *Store) GetShop(ctx context.Context, userID int) (Shop, error) {
	var shop Shop
	var err error
	if shop.Wallet, err = wallet(ctx, s.db, userID); err != nil {
		return Shop{}, err
	}
	if shop.ForMe, err = s.listOffers(ctx, "o.recipient_id = ?", userID); err != nil {
		return Shop{}, err
	}
	if shop.Mine, err = s.listOffers(ctx, "o.creator_id = ?", userID); err != nil {
		return Shop{}, err
	}

	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM users WHERE id <> ? ORDER BY name", userID)
	if err != nil {
		return Shop{}, fmt.Errorf("list players: %w", err)
	}
	defer rows.Close()
	shop.Players = []PlayerRef{}
	for rows.Next() {
		var p PlayerRef
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return Shop{}, err
		}
		shop.Players = append(shop.Players, p)
	}
	return shop, rows.Err()
}

// CreateOffer lists a reward from creatorID for recipientID.
func (s *Store) CreateOffer(ctx context.Context, creatorID, recipientID int, title string, price int) (Offer, error) {
	title = strings.ToUpper(strings.Join(strings.Fields(title), " "))
	if n := utf8.RuneCountInString(title); n < 1 || n > maxOfferTitle {
		return Offer{}, invalid("title must be 1 to %d characters", maxOfferTitle)
	}
	if price < 1 || price > maxOfferPrice {
		return Offer{}, invalid("price must be between 1 and %d XP", maxOfferPrice)
	}
	if recipientID == creatorID {
		return Offer{}, invalid("you can't create an offer for yourself")
	}
	if _, err := s.GetProfile(ctx, recipientID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Offer{}, invalid("that player does not exist")
		}
		return Offer{}, err
	}

	var id int
	if err := s.db.QueryRowContext(ctx,
		"INSERT INTO offers (creator_id, recipient_id, title, price) VALUES (?, ?, ?, ?) RETURNING id",
		creatorID, recipientID, title, price).Scan(&id); err != nil {
		return Offer{}, fmt.Errorf("create offer: %w", err)
	}
	return scanOffer(s.db.QueryRowContext(ctx, offerSelect+" WHERE o.id = ?", id))
}

// BuyOffer spends buyerID's XP on an offer made for them. The balance check
// and the purchase happen in one transaction, so XP can't be spent twice.
func (s *Store) BuyOffer(ctx context.Context, buyerID, offerID int) (Offer, Wallet, error) {
	var offer Offer
	var w Wallet
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		offer, err = scanOffer(tx.QueryRowContext(ctx, offerSelect+" WHERE o.id = ? AND o.recipient_id = ?", offerID, buyerID))
		if err != nil {
			return err
		}
		if offer.PurchasedAt != nil {
			return invalid("this offer was already bought")
		}
		if w, err = wallet(ctx, tx, buyerID); err != nil {
			return err
		}
		if w.Balance < offer.Price {
			return invalid("not enough XP: you have %d, it costs %d", w.Balance, offer.Price)
		}
		if err := tx.QueryRowContext(ctx, `
			UPDATE offers SET purchased_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
			WHERE id = ? RETURNING purchased_at`, offerID).Scan(&offer.PurchasedAt); err != nil {
			return fmt.Errorf("buy offer: %w", err)
		}
		w.Spent += offer.Price
		w.Balance -= offer.Price
		return nil
	})
	if err != nil {
		return Offer{}, Wallet{}, err
	}
	return offer, w, nil
}

// DeleteOffer withdraws an offer that creatorID listed and nobody bought yet.
func (s *Store) DeleteOffer(ctx context.Context, creatorID, offerID int) error {
	var purchased *string
	err := s.db.QueryRowContext(ctx,
		"SELECT purchased_at FROM offers WHERE id = ? AND creator_id = ?", offerID, creatorID).Scan(&purchased)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find offer: %w", err)
	}
	if purchased != nil {
		return invalid("a bought offer can't be deleted")
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM offers WHERE id = ?", offerID)
	return err
}

// --- Settings ---------------------------------------------------------------

// SetupCode returns the stored first-run setup code, creating it with gen the
// first time. It survives restarts until Setup removes it.
func (s *Store) SetupCode(ctx context.Context, gen func() string) (string, error) {
	var code string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'setup_code'").Scan(&code)
	if err == nil {
		return code, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read setup code: %w", err)
	}
	code = gen()
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO settings (key, value) VALUES ('setup_code', ?)", code); err != nil {
		return "", fmt.Errorf("save setup code: %w", err)
	}
	return code, nil
}
