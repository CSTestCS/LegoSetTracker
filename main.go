// Lego Set Tracker: an inventory of every set, part and minifigure you own.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const appName = "LegoSetTracker"

func main() {
	addr := flag.String("serve", "", "serve the interface on this loopback address (e.g. 127.0.0.1:8321) without opening a window")
	dir := flag.String("data", "", "keep all data in this folder instead of the user profile")
	pack := flag.String("pack", "", "download the catalogue and write it to this folder in the form the Android app carries")
	flag.Parse()
	if *pack != "" {
		if err := packLatest(*pack); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(*addr, *dir); err != nil {
		showError(err.Error())
		os.Exit(1)
	}
}

func packLatest(out string) error {
	tmp, err := os.MkdirTemp("", appName)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	a, err := newApp(filepath.Join(tmp, "data"), filepath.Join(tmp, "cache"))
	if err != nil {
		return err
	}
	if err := a.downloadCatalog(); err != nil {
		return err
	}
	return packCatalog(a.catalogDir(), out)
}

func run(addr, dir string) error {
	if addr == "" {
		if !firstInstance() {
			return nil
		}
	}
	dataDir, cacheDir := filepath.Join(dir, "data"), filepath.Join(dir, "cache")
	if dir == "" {
		cfg, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		dataDir, cacheDir = filepath.Join(cfg, appName), filepath.Join(cache, appName)
	}
	app, err := newApp(dataDir, cacheDir)
	if err != nil {
		return err
	}
	listen := addr
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	if !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
		return fmt.Errorf("%s is not a loopback address", listen)
	}
	host := ln.Addr().String()
	srv := &http.Server{Handler: app.handler(host), ReadHeaderTimeout: 10 * time.Second}
	app.start()
	if addr != "" {
		fmt.Println("http://" + host)
		return srv.Serve(ln)
	}
	go srv.Serve(ln)
	showWindow("http://"+host, filepath.Join(cacheDir, "webview"))
	return nil
}
