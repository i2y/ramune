package ramune

import (
	"errors"
	"fmt"
	"os"

	"github.com/i2y/ramune/internal/nodeos"
)

// processNativeCall implements the operations behind
// internalBinding('process_methods') and internalBinding('credentials').
func (r *Runtime) processNativeCall(op string, args []any) (any, error) {
	switch op {
	case "hrtime":
		ns := monotonicNanoseconds()
		return []any{float64(ns / 1e9), float64(ns % 1e9)}, nil
	case "uptime":
		return float64(monotonicNanoseconds()) / 1e9, nil
	case "rss":
		rss, err := nodeos.ResidentSetMemory()
		if err != nil {
			return uvFailure(err, "uv_resident_set_memory"), nil
		}
		return float64(rss), nil
	case "memoryUsage":
		rss, err := nodeos.ResidentSetMemory()
		if err != nil {
			return uvFailure(err, "uv_resident_set_memory"), nil
		}
		heapTotal, heapUsed, external := r.processHeapNumbers()
		// JavaScriptCore has no separate ArrayBuffer backing-store total in
		// JSGetMemoryUsageStatistics, so arrayBuffers is zero.
		return []any{float64(rss), heapTotal, heapUsed, external, 0.0}, nil
	case "cpuUsage":
		return rusagePair(false)
	case "threadCpuUsage":
		return rusagePair(true)
	case "resourceUsage":
		ru, err := nodeos.RusageInfo(false)
		if err != nil {
			return uvFailure(err, "uv_getrusage"), nil
		}
		return []any{
			float64(ru.UtimeSec)*1e6 + float64(ru.UtimeUsec), float64(ru.StimeSec)*1e6 + float64(ru.StimeUsec),
			float64(ru.MaxRSS), float64(ru.IXRSS), float64(ru.IDRSS), float64(ru.ISRSS), float64(ru.MinFlt), float64(ru.MajFlt),
			float64(ru.NSwap), float64(ru.InBlock), float64(ru.OuBlock), float64(ru.MsgSnd), float64(ru.MsgRcv), float64(ru.NSignals),
			float64(ru.Nvcsw), float64(ru.Nivcsw),
		}, nil
	case "availableMemory":
		return float64(nodeos.AvailableMemory()), nil
	case "constrainedMemory":
		return float64(nodeos.ConstrainedMemory()), nil
	case "rawDebug":
		fmt.Fprintln(os.Stderr, goFuncStringArg(args, 0))
		return nil, nil
	case "debugProcess":
		if err := r.checkKill(goFuncIntArg(args, 0)); err != nil {
			return nil, err
		}
		if err := debugProcessSignal(goFuncIntArg(args, 0)); err != nil {
			return posixFailure(err, "kill", ""), nil
		}
		return nil, nil
	case "abort":
		abortProcess()
		return nil, nil
	case "execve":
		if r.workerSelf != nil {
			return []any{"worker"}, nil
		}
		path := goFuncStringArg(args, 0)
		if err := r.perms.CheckRun(path); err != nil {
			return nil, err
		}
		argv := stringsOf(argAt(args, 1))
		env := stringsOf(argAt(args, 2))
		if err := execveProcess(path, argv, env); err != nil {
			return posixFailure(err, "execve", path), nil
		}
		return nil, nil
	case "env":
		name := goFuncStringArg(args, 0)
		if err := r.perms.CheckEnv(name); err != nil {
			return nil, nil
		}
		v, ok := r.env.get(name)
		if !ok {
			return nil, nil
		}
		return v, nil
	case "readEnvFile":
		// LoadEnvFile's permission check and Dotenv::ParsePath's read: the
		// file's bytes, ['denied', message, path], or null when it cannot
		// be read.
		path := goFuncStringArg(args, 0)
		if err := r.perms.CheckRead(path); err != nil {
			return []any{"denied", err.Error(), path}, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil
		}
		return data, nil
	case "argv0":
		if len(os.Args) != 0 {
			return os.Args[0], nil
		}
		return "", nil
	case "ppid":
		return float64(os.Getppid()), nil
	case "title":
		return processTitle(), nil
	case "setTitle":
		setProcessTitle(goFuncStringArg(args, 0))
		return nil, nil
	case "credentials":
		uid, euid, gid, egid, groups := nodeos.Credentials()
		gs := make([]any, len(groups))
		for i, g := range groups {
			gs[i] = float64(g)
		}
		return []any{float64(uid), float64(euid), float64(gid), float64(egid), gs}, nil
	case "uidByName":
		v, ok := nodeos.UserUID(goFuncStringArg(args, 0))
		if !ok {
			return nil, nil
		}
		return float64(v), nil
	case "gidByName":
		v, ok := nodeos.GroupGID(goFuncStringArg(args, 0))
		if !ok {
			return nil, nil
		}
		return float64(v), nil
	case "userName":
		v, ok := nodeos.UserName(uint32(goFuncIntArg(args, 0)))
		if !ok {
			return nil, nil
		}
		return v, nil
	case "setuid", "seteuid", "setgid", "setegid":
		id, ok := credentialID(args)
		if !ok {
			return float64(1), nil
		}
		var err error
		switch op {
		case "setuid":
			err = nodeos.SetUID(id)
		case "seteuid":
			err = nodeos.SetEUID(id)
		case "setgid":
			err = nodeos.SetGID(id)
		case "setegid":
			err = nodeos.SetEGID(id)
		}
		if err != nil {
			return posixFailure(err, op, ""), nil
		}
		return float64(0), nil
	case "setgroups":
		values, _ := argAt(args, 0).([]any)
		gids := make([]uint32, len(values))
		for i, v := range values {
			f, _ := v.(float64)
			gids[i] = uint32(f)
		}
		if err := nodeos.SetGroups(gids); err != nil {
			return posixFailure(err, "setgroups", ""), nil
		}
		return float64(0), nil
	case "ownsProcessState":
		return r.workerSelf == nil, nil
	case "initgroups":
		user := goFuncStringArg(args, 0)
		if user == "" {
			name, ok := nodeos.UserName(uint32(goFuncIntArg(args, 0)))
			if !ok {
				return float64(1), nil
			}
			user = name
		}
		gid, ok := credentialIDAt(args, 1)
		if !ok {
			return float64(2), nil
		}
		if err := nodeos.InitGroups(user, gid); err != nil {
			return posixFailure(err, "initgroups", ""), nil
		}
		return float64(0), nil
	}
	return nil, errors.New("process native: unknown operation " + op)
}

func stringsOf(v any) []string {
	values, _ := v.([]any)
	out := make([]string, len(values))
	for i, x := range values {
		out[i], _ = x.(string)
	}
	return out
}

func credentialID(args []any) (uint32, bool) { return credentialIDAt(args, 0) }
func credentialIDAt(args []any, i int) (uint32, bool) {
	switch v := argAt(args, i).(type) {
	case float64:
		return uint32(v), true
	case string:
		if op := argAt(args, i+1); op == "group" {
			return nodeos.GroupGID(v)
		}
		return nodeos.UserUID(v)
	}
	return 0, false
}

// posixFailure is the positive-errno failure of a direct POSIX call, whose
// JavaScript binding turns it into src/api/exceptions.cc's ErrnoException.
func posixFailure(err error, syscallName, path string) []any {
	errno := errnoErrno(err)
	text := errno.Error()
	if len(text) != 0 && text[0] >= 'a' && text[0] <= 'z' {
		// Go's errno strings are the C library's messages with the first
		// letter lowercased; ErrnoException shows strerror's text.
		text = string(text[0]-'a'+'A') + text[1:]
	}
	return []any{"posixerror", float64(errno), text, syscallName, path}
}

func rusagePair(thread bool) (any, error) {
	ru, err := nodeos.RusageInfo(thread)
	if err != nil {
		name := "uv_getrusage"
		if thread {
			name = "uv_getrusage_thread"
		}
		return uvFailure(err, name), nil
	}
	return []any{float64(ru.UtimeSec)*1e6 + float64(ru.UtimeUsec), float64(ru.StimeSec)*1e6 + float64(ru.StimeUsec)}, nil
}
