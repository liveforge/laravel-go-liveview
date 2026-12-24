// Command minify writes client/live.min.js, the script the engine serves
// outside development, from client/live.js. go generate runs it; esbuild
// is fetched for the run, so the module doesn't depend on it.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"os/exec"
)

const esbuild = "github.com/evanw/esbuild/cmd/esbuild@v0.27.0"

func main() {
	src, err := os.ReadFile("client/live.js")
	if err != nil {
		log.Fatal(err)
	}
	sum := sha256.Sum256(src)
	cmd := exec.Command("go", "run", esbuild, "client/live.js", "--minify", "--target=es2020", "--charset=utf8",
		"--banner:js=// live.js "+hex.EncodeToString(sum[:]), "--log-level=warning", "--outfile=client/live.min.js")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
