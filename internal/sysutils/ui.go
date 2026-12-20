package sysutils

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// AskConfirmation prompts the user for explicit yes/no confirmation on both
// SERVER and CLIENT roles so destructive operations (e.g. rollback, setup)
// never run silently without operator consent.
func AskConfirmation(prompt string) bool {
	fmt.Printf("%s (y/N) ", prompt)
	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	if err != nil {
		Info("Skipping...")
		return false
	}
	input = strings.TrimSpace(input)
	if input == "y" || input == "Y" {
		return true
	}
	Info("Skipping...")
	return false
}

// AskInput prompts the user for string input.
func AskInput(prompt string) string {
	fmt.Printf("%s: ", prompt)
	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimSpace(input)
}
