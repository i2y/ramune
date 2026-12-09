package ramune

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/i2y/ramune/internal/cronexpr"
)

type cronEntry struct {
	name     string
	schedule cronexpr.Schedule
	next     time.Time
}

type cronManager struct {
	mu      sync.Mutex
	entries []cronEntry
	fired   []string // names of entries that fired, consumed by ProcessEvents
	wake    func()
}

func (cm *cronManager) ProcessEvents(r *Runtime) {
	cm.mu.Lock()
	if len(cm.entries) == 0 {
		cm.mu.Unlock()
		return
	}
	now := time.Now()
	for i := range cm.entries {
		if !cm.entries[i].next.IsZero() && now.After(cm.entries[i].next) {
			cm.fired = append(cm.fired, cm.entries[i].name)
			cm.entries[i].next = cm.entries[i].schedule.NextAfter(now)
		}
	}
	fired := cm.fired
	cm.fired = nil
	cm.mu.Unlock()

	for _, name := range fired {
		nameJSON, _ := json.Marshal(name)
		r.execLocked(`if (globalThis.__cronFire) globalThis.__cronFire(` + string(nameJSON) + `);`)
	}
}

func (cm *cronManager) HasActive() bool {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return len(cm.entries) > 0
}

func (cm *cronManager) Close() {
	cm.mu.Lock()
	cm.entries = nil
	cm.mu.Unlock()
}

func (cm *cronManager) add(name, schedule string) error {
	s, err := cronexpr.Parse(schedule)
	if err != nil {
		return err
	}
	cm.mu.Lock()
	cm.entries = append(cm.entries, cronEntry{
		name:     name,
		schedule: s,
		next:     s.NextAfter(time.Now()),
	})
	cm.mu.Unlock()
	return nil
}

func goBunCronAdd(cm *cronManager) func([]any) (any, error) {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("cron: name and schedule required")
		}
		name, _ := args[0].(string)
		schedule, _ := args[1].(string)
		if err := cm.add(name, schedule); err != nil {
			return nil, err
		}
		return nil, nil
	}
}

func goBunCronRemove(cm *cronManager) func([]any) (any, error) {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("cron: name required")
		}
		name, _ := args[0].(string)
		cm.mu.Lock()
		for i := 0; i < len(cm.entries); i++ {
			if cm.entries[i].name == name {
				cm.entries = append(cm.entries[:i], cm.entries[i+1:]...)
				break
			}
		}
		cm.mu.Unlock()
		return nil, nil
	}
}

func goBunCronList(cm *cronManager) func([]any) (any, error) {
	return func(args []any) (any, error) {
		cm.mu.Lock()
		names := make([]string, 0, len(cm.entries))
		for _, e := range cm.entries {
			names = append(names, e.name)
		}
		cm.mu.Unlock()
		out, _ := json.Marshal(names)
		return string(out), nil
	}
}

func (r *Runtime) installCron() error {
	cm := &cronManager{wake: r.Wake}
	r.customTickMgrs = append(r.customTickMgrs, cm)

	if err := r.registerFuncLocked("__go_cron_add", goBunCronAdd(cm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_cron_remove", goBunCronRemove(cm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_cron_list", goBunCronList(cm)); err != nil {
		return err
	}

	return r.execLocked(`(function() {
	var _handlers = {};
	globalThis.__cronFire = function(name) {
		if (_handlers[name]) _handlers[name]();
	};
	globalThis.Ramune.cron = function(name, schedule, handler) {
		_handlers[name] = handler;
		__go_cron_add(name, schedule);
	};
	globalThis.Ramune.cron.remove = function(name) {
		delete _handlers[name];
		__go_cron_remove(name);
	};
	globalThis.Ramune.cron.list = function() {
		return JSON.parse(__go_cron_list());
	};
})();`)
}
