package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/shiuoei/stools/internal/update"
)

func main() {
	mode := flag.String("mode", "verify", "verify or check-key")
	configPath := flag.String("config", "mygo.json", "application configuration")
	dir := flag.String("dir", "", "MyGo Windows build directory")
	jsonOutput := flag.Bool("json", false, "output verified artifact names as JSON")
	flag.Parse()
	if err := run(*mode, *configPath, *dir, *jsonOutput); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(mode, configPath, dir string, jsonOutput bool) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var cfg update.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if mode == "check-key" {
		if err := update.CheckSigningKey(cfg.Updates.PublicKey, os.Getenv("MYGO_UPDATER_PRIVATE_KEY")); err != nil {
			return err
		}
		fmt.Println("Update signing key matches the configured public key.")
		return nil
	}
	if mode != "verify" || dir == "" {
		return fmt.Errorf("verify requires a build directory")
	}
	names, err := update.VerifyBundle(dir, cfg)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(names)
	}
	fmt.Println("Signed MyGo update archive, deltas and manifest verified.")
	return nil
}
