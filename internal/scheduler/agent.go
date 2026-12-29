package scheduler

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/petersapountzis/ios-reup/internal/tool"
	"howett.net/plist"
)

const label = "local.ios-reup.hourly"

func Configure(home, root string, enable bool) error {
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	folder := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	file := filepath.Join(folder, label+".plist")
	if _, err := tool.Run("launchctl", "print", domain+"/"+label); err == nil {
		if _, err = tool.Run("launchctl", "bootout", domain+"/"+label); err != nil {
			return err
		}
	}
	if !enable {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Println("Hourly checks disabled")
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dest := filepath.Join(root, "ios-reup")
	if exe != dest {
		if _, err = tool.Run("ditto", exe, dest+".new"); err != nil {
			return err
		}
		if err = os.Rename(dest+".new", dest); err != nil {
			return err
		}
	}
	data, err := plist.MarshalIndent(map[string]any{"Label": label, "ProgramArguments": []string{dest, "tick"}, "StartCalendarInterval": map[string]int{"Minute": 17}, "RunAtLoad": true, "ProcessType": "Background"}, plist.XMLFormat, "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(file, data, 0600); err != nil {
		return err
	}
	if _, err = tool.Run("launchctl", "bootstrap", domain, file); err != nil {
		return err
	}
	fmt.Println("Hourly checks enabled. Log:", filepath.Join(root, "agent.log"))
	return nil
}

func Tick(root string, check func() error) error {
	path := filepath.Join(root, "agent.log")
	if stat, err := os.Stat(path); err == nil && stat.Size() > 256*1024 {
		if err = os.Rename(path, path+".old"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	stdout := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = stdout }()
	fmt.Println(time.Now().Format(time.RFC3339))
	if err = check(); err != nil {
		fmt.Println("Check failed, retry next hour:", err)
		return err
	}
	fmt.Println("Check complete")
	return nil
}

func Loaded() bool {
	service := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
	_, err := tool.Run("launchctl", "print", service)
	return err == nil
}
