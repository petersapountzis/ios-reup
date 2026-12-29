package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/petersapountzis/ios-reup/internal/provisioning"
	"github.com/petersapountzis/ios-reup/internal/renewal"
	"github.com/petersapountzis/ios-reup/internal/scheduler"
	"github.com/petersapountzis/ios-reup/internal/tool"
)

const usage = `ios-reup add PATH.app DEVICE_UDID   enroll exact installed build
         status                     show renewal windows
         check                      verify signatures and query phone
         prepare                    request and verify profiles without installing
         run                        renew due apps only
         enable | disable           manage hourly login agent
         forget KEY                 remove local enrollment only`

func cli(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root := filepath.Join(home, "Library", "Application Support", "ios-reup")
	cache := filepath.Join(home, "Library", "Developer", "Xcode", "UserData", "Provisioning Profiles")
	hold := filepath.Join(root, "held-profiles")
	m := renewal.Manager{Root: root, Cache: cache, Hold: hold, Run: tool.Run}
	if err = os.MkdirAll(filepath.Join(root, "apps"), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	flags := syscall.LOCK_EX | syscall.LOCK_NB
	if args[0] == "tick" {
		flags = syscall.LOCK_EX
	}
	if syscall.Flock(int(lock.Fd()), flags) != nil {
		return fmt.Errorf("another ios-reup operation is active")
	}
	if err = provisioning.Restore(cache, hold); err != nil {
		return err
	}
	if len(args) == 3 && args[0] == "add" {
		return m.Enroll(args[1], args[2])
	}
	if len(args) == 2 && args[0] == "forget" {
		return m.Forget(args[1])
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch args[0] {
	case "status":
		fmt.Println("Hourly agent loaded:", scheduler.Loaded())
		return m.Each("status")
	case "check", "prepare", "run":
		return m.Each(args[0])
	case "enable", "disable":
		return scheduler.Configure(home, root, args[0] == "enable")
	case "tick":
		return scheduler.Tick(root, func() error { return m.Each("run") })
	}
	return errors.New(usage)
}

func main() {
	syscall.Umask(0077)
	if err := cli(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
