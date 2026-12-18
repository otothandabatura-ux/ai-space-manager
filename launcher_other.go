//go:build !windows

package main

import "errors"

type uiProcess struct{}

func (u *uiProcess) Wait() error { return nil }

func launchUI(string, string, bool) (*uiProcess, error) {
	return nil, errors.New("当前构建仅支持 Windows 应用窗口")
}
