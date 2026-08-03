// Command server wires the production wallet: Fiber + MySQL + the real
// clock + real UUIDs. The simulator wires the same service with fakes
// instead — see internal/sim.
package main

import (
	"database/sql"
	"log"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/vnay92/sameseed/internal/api"
	mysqlstore "github.com/vnay92/sameseed/internal/store/mysql"
	"github.com/vnay92/sameseed/internal/wallet"
)

// The production implementations of the wallet's ports.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

type uuidGen struct{}

func (uuidGen) NewID() string { return uuid.NewString() }

func main() {
	dsn := envOr("MYSQL_DSN", "wallet:wallet@tcp(127.0.0.1:3307)/wallet?parseTime=true")
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	if err := pingWithRetry(db, 20, 500*time.Millisecond); err != nil {
		log.Fatalf("mysql not reachable at %s (did you run `make up`?): %v", dsn, err)
	}

	svc := wallet.New(mysqlstore.New(db), systemClock{}, uuidGen{})
	mode := "BROKEN (set WALLET_SAFE=1 for the fixed paths)"
	if svc.Safe() {
		mode = "SAFE"
	}

	app := fiber.New(fiber.Config{AppName: "sameseed wallet"})
	api.New(svc).Register(app)

	addr := envOr("ADDR", ":8080")
	log.Printf("wallet listening on %s — mode: %s", addr, mode)
	if err := app.Listen(addr); err != nil {
		log.Fatal(err)
	}
}

func pingWithRetry(db *sql.DB, attempts int, wait time.Duration) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = db.Ping(); err == nil {
			return nil
		}
		time.Sleep(wait)
	}
	return err
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
