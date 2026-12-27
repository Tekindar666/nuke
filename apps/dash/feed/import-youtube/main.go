// Command import-youtube adds the channels in Google Takeout's subscriptions.csv to the sources file.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/Tekindar666/nuke/feed"
)

func main() {
	log.SetFlags(0)
	sources := flag.String("sources", "feed/config/sources.json", "sources file to add the channels to")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: go run ./feed/import-youtube [-sources file] subscriptions.csv")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	added, skipped, err := run(*sources, flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d channels added, %d already there\n", added, skipped)
}

func run(sources, subscriptions string) (added, skipped int, err error) {
	file, err := os.ReadFile(sources)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, fmt.Errorf("%s %w", sources, feed.ErrNoSourcesFile)
	}
	if err != nil {
		return 0, 0, err
	}
	csv, err := os.Open(subscriptions)
	if err != nil {
		return 0, 0, err
	}
	defer csv.Close()
	out, added, skipped, err := feed.ImportYouTube(file, csv)
	if err != nil || added == 0 {
		return added, skipped, err
	}
	return added, skipped, replace(sources, out)
}

// replace renames a temp file over path, so dash never reads half a file. The mode is kept.
func replace(path string, content []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sources-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(content); err != nil {
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
