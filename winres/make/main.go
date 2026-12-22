// Writes the .syso files (see winres.go). From app/: go run ./winres/make
package main

import (
	"fmt"
	"log"
	"os"
	"regexp"

	"margintools/app/winres"
)

func main() {
	src, err := os.ReadFile("main.go")
	if err != nil {
		log.Fatal("run this from the app folder: ", err)
	}
	m := regexp.MustCompile(`(?m)^const appVersion = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		log.Fatal("no appVersion in main.go")
	}
	ico, err := os.ReadFile("assets/app.ico")
	if err != nil {
		log.Fatal(err)
	}
	for arch := range winres.Machines {
		b, err := winres.Build(arch, string(m[1]), ico)
		if err == nil {
			err = os.WriteFile(winres.File(arch), b, 0o644)
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", winres.File(arch), "for version", string(m[1]))
	}
}
