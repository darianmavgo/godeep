package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// hostSettings is this computer's godeep.db.
func hostSettings() (*settings.Store, error) {
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return nil, err
	}
	return settings.Open(vol), nil
}

// keepAccount asks a person at the terminal for the account of a site and puts
// it in godeep.db, the password encrypted. It is never shown.
func keepAccount(site string) error {
	in := int(os.Stdin.Fd())
	if !term.IsTerminal(in) {
		return errors.New("-account asks for the password at a terminal, and there is none")
	}
	origin, err := settings.NormalizeWebOrigin(site)
	if err != nil {
		return err
	}
	fmt.Printf("User name at %s: ", origin)
	name, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return err
	}
	fmt.Print("Password (it isn't shown): ")
	password, err := term.ReadPassword(in)
	fmt.Println()
	if err != nil {
		return err
	}
	st, err := hostSettings()
	if err != nil {
		return err
	}
	if err := st.WebSecretSet(context.Background(), origin, strings.TrimSpace(name), string(password)); err != nil {
		return err
	}
	fmt.Println("Kept in", st.Path())
	return nil
}
