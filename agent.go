package main

import (
	"fmt"
	"os"
	"time"

	"howett.net/plist"
)

const label = "local.ios-reup.hourly"

func agent(home string, enable bool) error {
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	folder := join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	file := join(folder, label+".plist")
	if _, err := command("launchctl", "print", domain+"/"+label); err == nil {
		if _, err = command("launchctl", "bootout", domain+"/"+label); err != nil {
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
	dest := join(root, "ios-reup")
	if exe != dest {
		if _, err = command("ditto", exe, dest+".new"); err != nil {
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
	if _, err = command("launchctl", "bootstrap", domain, file); err != nil {
		return err
	}
	fmt.Println("Hourly checks enabled. Log:", join(root, "agent.log"))
	return nil
}

func tick() error {
	path := join(root, "agent.log")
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
	if err = each("run"); err != nil {
		fmt.Println("Check failed, retry next hour:", err)
		return err
	}
	fmt.Println("Check complete")
	return nil
}
