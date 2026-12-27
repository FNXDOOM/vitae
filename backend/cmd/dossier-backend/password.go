package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"golang.org/x/term"
)

// Never accept a password in arguments or put it in process logs.
func hashPassword() error {
	fd := int(os.Stdin.Fd())
	var password []byte
	if term.IsTerminal(fd) {
		read := func(prompt string) ([]byte, error) {
			fmt.Fprint(os.Stderr, prompt)
			p, err := term.ReadPassword(fd)
			fmt.Fprintln(os.Stderr)
			return p, err
		}
		first, err := read("Password: ")
		if err != nil {
			return err
		}
		defer clear(first)
		second, err := read("Same again: ")
		if err != nil {
			return err
		}
		defer clear(second)
		if !bytes.Equal(first, second) {
			return errors.New("passwords did not match")
		}
		password = first
	} else {
		input := bufio.NewScanner(os.Stdin)
		input.Buffer(make([]byte, 4098), 4098)
		if !input.Scan() {
			return errors.New("expected one password line of up to 4096 bytes on standard input")
		}
		password = input.Bytes()
		defer clear(password)
	}
	if !utf8.Valid(password) {
		return errors.New("expected UTF-8 input")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, hash)
	return err
}
