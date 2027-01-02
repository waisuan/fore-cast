package credentials

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/waisuan/alfred/internal/context"
)

// ErrExists is returned when a login already exists in another letter case.
var ErrExists = errors.New("login already exists")

// Service defines operations on user credentials.
//
//go:generate mockgen -destination=./mock_service.go -package=credentials -source=credentials.go
type Service interface {
	Get(userName string) (*Credential, error)
	// Upsert creates a login, or replaces the password of the one spelled exactly
	// userName. It returns ErrExists if the name exists only in another letter case.
	Upsert(userName, passwordEnc string, role string) error
}

type service struct {
	conn *sql.DB
}

// NewService wraps an existing *sql.DB with credentials operations.
func NewService(conn *sql.DB) Service {
	return &service{conn: conn}
}

// Credential holds encrypted credentials for a user.
type Credential struct {
	UserName    string
	PasswordEnc string
	Role        string
}

func (s *service) Get(userName string) (*Credential, error) {
	var c Credential
	err := s.conn.QueryRow(`
		SELECT user_name, password_enc, role FROM user_credentials WHERE user_name = $1`,
		userName).Scan(&c.UserName, &c.PasswordEnc, &c.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *service) Upsert(userName, passwordEnc, role string) error {
	if role == "" {
		role = context.RoleNonAdmin
	}
	tx, err := s.conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Block other writers until commit, so two casings of a new name cannot both pass the check.
	if _, err := tx.Exec(`LOCK TABLE user_credentials IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	var stored string
	err = tx.QueryRow(`
		SELECT user_name FROM user_credentials WHERE lower(user_name) = lower($1)
		ORDER BY user_name = $1 DESC LIMIT 1`, userName).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && stored != userName {
		return fmt.Errorf("%w as %q; use that spelling", ErrExists, stored)
	}
	if _, err := tx.Exec(`
		INSERT INTO user_credentials (user_name, password_enc, role) VALUES ($1, $2, $3)
		ON CONFLICT (user_name) DO UPDATE SET password_enc = EXCLUDED.password_enc`,
		userName, passwordEnc, role); err != nil {
		return err
	}
	return tx.Commit()
}
