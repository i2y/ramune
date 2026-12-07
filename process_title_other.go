//go:build !darwin && !linux

package ramune

import (
	"os"
	"sync"
)

var processTitleState struct {
	sync.Mutex
	title string
	set   bool
}

func processTitle() string {
	processTitleState.Lock()
	defer processTitleState.Unlock()
	if processTitleState.set {
		return processTitleState.title
	}
	return os.Args[0]
}

func setProcessTitle(title string) {
	processTitleState.Lock()
	processTitleState.title = title
	processTitleState.set = true
	processTitleState.Unlock()
}
