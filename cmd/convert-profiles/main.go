// Command convert-profiles rebuilds profiles/bambu from Elegoo Slicer's presets and,
// with -bundle, writes the file that Bambu Studio imports.
//
//	go run ./cmd/convert-profiles -bundle dist/centauri-carbon.bbscfg
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/Stephan2620/centauri-bambu/internal/profiles"
)

func main() {
	log.SetFlags(0)
	dir := flag.String("profiles", "profiles", "folder with elegoo/ and extra/; bambu/ is rewritten")
	bundle := flag.String("bundle", "", "also write this .bbscfg file")
	flag.Parse()
	if err := run(*dir, *bundle); err != nil {
		log.Fatal(err)
	}
}

func run(dir, bundle string) error {
	source, err := profiles.Load(os.DirFS(filepath.Join(dir, "elegoo")), os.DirFS(filepath.Join(dir, "extra")))
	if err != nil {
		return err
	}
	presets, err := profiles.Convert(source)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, "bambu")
	for _, kind := range []string{"machine", "process", "filament"} {
		if err := os.RemoveAll(filepath.Join(out, kind)); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(out, kind), 0o755); err != nil {
			return err
		}
	}
	for _, p := range presets {
		data, err := p.Encode()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, p.Type(), p.Name()+".json"), data, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%d presets written to %s\n", len(presets), out)
	if bundle == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		return err
	}
	f, err := os.Create(bundle)
	if err != nil {
		return err
	}
	if err := profiles.WriteBundle(f, presets); err != nil {
		f.Close()
		return err
	}
	fmt.Println("bundle written to", bundle)
	return f.Close()
}
