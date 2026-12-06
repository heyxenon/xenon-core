// Command xenon-sign writes the signed list of releases that the apps'
// update check reads. See internal/update/README.md.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/heyxenon/xenon/libxenon/internal/update"
)

func main() {
	keyFile := flag.String("key", "", "the private key: a PEM file, or base64 of the 32-byte seed as Sparkle's generate_keys -x writes it")
	url := flag.String("url", "https://heyxenon.com/files", "where the files are published")
	version := flag.String("version", "", "the version people see, e.g. 0.2")
	build := flag.Int64("build", 0, "the build number, higher than the last one")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: xenon-sign -key FILE -version V -build N platform=file… > latest.json")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *keyFile == "" || *version == "" || *build <= 0 || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	key, err := readKey(*keyFile)
	if err != nil {
		log.Fatal(err)
	}
	releases := map[string]update.Release{}
	for _, arg := range flag.Args() {
		platform, file, ok := strings.Cut(arg, "=")
		if !ok {
			log.Fatalf("%q is not platform=file", arg)
		}
		size, sum, err := measure(file)
		if err != nil {
			log.Fatal(err)
		}
		releases[platform] = update.Release{Version: *version, Build: *build, URL: *url + "/" + filepath.Base(file), Size: size, SHA256: sum}
	}
	list, err := update.Sign(releases, key)
	if err != nil {
		log.Fatal(err)
	}
	os.Stdout.Write(append(list, '\n'))
}

func readKey(file string) (ed25519.PrivateKey, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(text); block != nil {
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if ed, ok := key.(ed25519.PrivateKey); ok {
			return ed, nil
		}
		return nil, fmt.Errorf("the key is not an ed25519 key: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
	if err != nil {
		return nil, err
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	}
	return nil, fmt.Errorf("the key has %d bytes, not a 32-byte seed; export it again with a current Sparkle", len(raw))
}

func measure(file string) (int64, string, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	return n, hex.EncodeToString(sum.Sum(nil)), err
}
