package credentials_test

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	appctx "github.com/waisuan/alfred/internal/context"
	"github.com/waisuan/alfred/internal/credentials"
	"github.com/waisuan/alfred/internal/deps"
	migrations "github.com/waisuan/alfred/migrations"
)

type ServiceSuite struct {
	suite.Suite
	container *postgres.PostgresContainer
	conn      *sql.DB
	svc       credentials.Service
	ctx       context.Context
}

func (s *ServiceSuite) SetupSuite() {
	s.ctx = context.Background()

	ctr, err := postgres.Run(s.ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("credstest"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		postgres.BasicWaitStrategies(),
	)
	s.Require().NoError(err)
	s.container = ctr

	connStr, err := ctr.ConnectionString(s.ctx, "sslmode=disable")
	s.Require().NoError(err)

	cfg := &deps.Config{DatabaseURL: connStr}
	conn, err := deps.NewPostgresClient(cfg, migrations.FS)
	s.Require().NoError(err)

	s.conn = conn
	s.svc = credentials.NewService(conn)
}

func (s *ServiceSuite) TearDownSuite() {
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.container != nil {
		if err := testcontainers.TerminateContainer(s.container); err != nil {
			log.Printf("failed to terminate container: %v", err)
		}
	}
}

func (s *ServiceSuite) TearDownTest() {
	_, _ = s.conn.Exec("DELETE FROM booking_presets")
	_, _ = s.conn.Exec("DELETE FROM user_credentials")
}

func (s *ServiceSuite) TestUpsert_Insert_And_Get() {
	err := s.svc.Upsert("alice", "encrypted-pw", appctx.RoleNonAdmin)
	s.Require().NoError(err)

	c, err := s.svc.Get("alice")
	s.Require().NoError(err)
	s.Require().NotNil(c)
	s.Assert().Equal("alice", c.UserName)
	s.Assert().Equal("encrypted-pw", c.PasswordEnc)
	s.Assert().Equal(appctx.RoleNonAdmin, c.Role)
}

func (s *ServiceSuite) TestUpsert_Update() {
	err := s.svc.Upsert("bob", "v1", appctx.RoleAdmin)
	s.Require().NoError(err)

	err = s.svc.Upsert("bob", "v2", appctx.RoleNonAdmin)
	s.Require().NoError(err)

	c, err := s.svc.Get("bob")
	s.Require().NoError(err)
	s.Require().NotNil(c)
	s.Assert().Equal("v2", c.PasswordEnc)
	s.Assert().Equal(appctx.RoleAdmin, c.Role)
}

func (s *ServiceSuite) TestGet_NotFound() {
	c, err := s.svc.Get("nobody")
	s.Require().NoError(err)
	s.Assert().Nil(c)
}

func (s *ServiceSuite) TestGet_MultipleUsers() {
	err := s.svc.Upsert("user1", "pw1", appctx.RoleNonAdmin)
	s.Require().NoError(err)
	err = s.svc.Upsert("user2", "pw2", appctx.RoleNonAdmin)
	s.Require().NoError(err)

	c1, err := s.svc.Get("user1")
	s.Require().NoError(err)
	s.Require().NotNil(c1)
	s.Assert().Equal("pw1", c1.PasswordEnc)

	c2, err := s.svc.Get("user2")
	s.Require().NoError(err)
	s.Require().NotNil(c2)
	s.Assert().Equal("pw2", c2.PasswordEnc)
}

func (s *ServiceSuite) userRows() int {
	var n int
	s.Require().NoError(s.conn.QueryRow("SELECT count(*) FROM user_credentials").Scan(&n))
	return n
}

func (s *ServiceSuite) TestUpsert_AnotherCaseRefused() {
	s.Require().NoError(s.svc.Upsert("Alice", "v1", appctx.RoleNonAdmin))

	err := s.svc.Upsert("aLICE", "v2", appctx.RoleAdmin)
	s.Require().ErrorIs(err, credentials.ErrExists)
	s.Assert().EqualError(err, `login already exists as "Alice"; use that spelling`)

	c, err := s.svc.Get("Alice")
	s.Require().NoError(err)
	s.Require().NotNil(c)
	s.Assert().Equal("v1", c.PasswordEnc)
	s.Assert().Equal(appctx.RoleNonAdmin, c.Role)
	s.Assert().Equal(1, s.userRows())
}

func (s *ServiceSuite) TestUpsert_ConcurrentCasingsCreateOne() {
	names := []string{"Racer", "racer", "RACER", "rAcer", "raCer", "racEr", "raceR", "RAcer"}
	errs := make([]error, len(names))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = s.svc.Upsert(name, "pw", appctx.RoleNonAdmin)
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		s.Assert().ErrorIs(err, credentials.ErrExists)
	}
	s.Assert().Equal(1, created)
	s.Assert().Equal(1, s.userRows())
}

func (s *ServiceSuite) TestUpsert_ExistingDuplicates() {
	_, err := s.conn.Exec(`INSERT INTO user_credentials (user_name, password_enc, role)
		VALUES ('Carol', 'v1', 'NON_ADMIN'), ('carol', 'v1', 'NON_ADMIN')`)
	s.Require().NoError(err)

	for _, name := range []string{"Carol", "carol"} {
		s.Require().NoError(s.svc.Upsert(name, "v2", appctx.RoleNonAdmin))
		c, err := s.svc.Get(name)
		s.Require().NoError(err)
		s.Require().NotNil(c)
		s.Assert().Equal("v2", c.PasswordEnc)
	}
	s.Assert().ErrorIs(s.svc.Upsert("CAROL", "v3", appctx.RoleNonAdmin), credentials.ErrExists)
	s.Assert().Equal(2, s.userRows())
}

func TestServiceSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, new(ServiceSuite))
}
