// SPDX-License-Identifier: GPL-2.0-only
//go:build !linux || !s1services

package main

import "errors"

func serviceCommand(_ []string) error    { return errors.New("service selector unavailable") }
func serviceUI() string                  { return remoteDir }
func lockServiceUpdate() (func(), error) { return func() {}, nil }
