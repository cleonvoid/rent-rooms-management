// Command admin is the owner's tool: migrate, create-admin, create-landlord, reset-password (SPEC-01 §3 Owner command).
// Names and phone numbers are asked for, never taken as arguments, so they stay out of shell history. Connects as owner.
//
//	OWNER_DATABASE_URL=postgres://owner:…@localhost:5432/rentrooms LOGIN_KEY=… go run ./cmd/admin create-landlord
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
)

const usage = "usage: admin migrate | create-admin | create-landlord | reset-password"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err) // errors carry reason codes, never a name, number or password
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New(usage)
	}
	url := os.Getenv("OWNER_DATABASE_URL")
	if url == "" {
		return errors.New("OWNER_DATABASE_URL is not set")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("OWNER_DATABASE_URL is not a valid connection string") // the parse error may echo the password
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	in := bufio.NewScanner(os.Stdin)
	ask := func(prompt string) string {
		fmt.Print(prompt)
		if !in.Scan() { // Ctrl-D or a closed input: stop before anything is called or audited
			fmt.Println()
			os.Exit(1)
		}
		return strings.TrimSpace(in.Text())
	}

	var password string
	switch os.Args[1] {
	case "migrate":
		if err := admin.Migrate(ctx, pool); err != nil {
			return err
		}
		fmt.Println("migrated")
		return nil
	case "create-admin":
		password, err = admin.CreateAdmin(ctx, pool, ask("Admin phone number: "))
	case "create-landlord":
		name := ask("Landlord name: ")
		password, err = admin.CreateLandlord(ctx, pool, name, ask("Phone number: "))
	case "reset-password":
		// LOGIN_KEY keys the number's wait, which the reset clears (DEC-4); ResetPassword checks it.
		password, err = admin.ResetPassword(ctx, pool, []byte(os.Getenv("LOGIN_KEY")), ask("Phone number: "))
	default:
		return errors.New(usage)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Password (shown once, give it to them): %s\n", password)
	return nil
}
