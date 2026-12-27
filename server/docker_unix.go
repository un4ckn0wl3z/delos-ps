//go:build unix

package main

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// dropRoot: the Docker image starts as root only to give the data folder to the user
// that PUID and PGID name, and then becomes that user for good.
func dropRoot(data string) {
	if os.Getenv("DELOSPS_DOCKER") == "" || os.Getuid() != 0 {
		return
	}
	uid, err := strconv.Atoi(envOr("PUID", "1000"))
	gid, err2 := strconv.Atoi(envOr("PGID", "1000"))
	if err != nil || err2 != nil || uid < 0 || gid < 0 {
		log.Fatal("PUID and PGID have to be numbers")
	}
	if uid == 0 {
		return
	}
	must := func(what string, err error) {
		if err != nil {
			log.Fatal(fmt.Errorf("%s: %w", what, err))
		}
	}
	must("make the data folder", os.MkdirAll(data, 0o700))
	_ = filepath.WalkDir(data, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if st, err := d.Info(); err == nil {
			if x, ok := st.Sys().(*syscall.Stat_t); ok && (int(x.Uid) != uid || int(x.Gid) != gid) {
				if err := os.Lchown(p, uid, gid); err != nil {
					log.Printf("data folder: %v", err)
				}
			}
		}
		return nil
	})
	must("drop groups", syscall.Setgroups([]int{gid}))
	must("become the group", syscall.Setgid(gid))
	must("become the user", syscall.Setuid(uid))
	os.Setenv("HOME", data)
}
