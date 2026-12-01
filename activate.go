package main

import (
	"context"
	"log"
	"os/exec"
	"runtime"
)

// activateCommand は goos で bundleID のアプリを前に出すコマンドを返す。前に出せなければ nil。
func activateCommand(goos, bundleID string) []string {
	if goos != "darwin" || bundleID == "" {
		return nil
	}
	return []string{"open", "-b", bundleID}
}

// focusAndActivate は focus でペインに移動したあと、herdr を表示しているアプリを前に出す。
// 前に出せなくても、ペインの移動は成功として扱う。
func focusAndActivate(focus func(context.Context, string) error, bundleID string) func(context.Context, string) error {
	return func(ctx context.Context, pane string) error {
		if err := focus(ctx, pane); err != nil {
			return err
		}
		args := activateCommand(runtime.GOOS, bundleID)
		if args == nil {
			return nil
		}
		if err := exec.CommandContext(ctx, args[0], args[1:]...).Run(); err != nil {
			log.Printf("%s を前に出せません: %v", bundleID, err)
		}
		return nil
	}
}
