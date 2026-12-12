//go:build !darwin && !linux

package filestore

func dirRemoved(sys, int) bool { return false }

func dirBudget() int { return 64 }
