package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"strings"
)

const DefaultRunAs = "runner"

var ErrRunAs = errors.New("agent: run-as user")

type RunUser struct {
	Name   string
	UID    uint32
	GID    uint32
	Groups []uint32
	Home   string
}

type UserDB interface {
	Lookup(name string) (*user.User, error)
	GroupIDs(u *user.User) ([]string, error)
}

type OSUsers struct{}

func (OSUsers) Lookup(name string) (*user.User, error) { return user.Lookup(name) }

func (OSUsers) GroupIDs(u *user.User) ([]string, error) { return u.GroupIds() }

func ResolveRunAs(name string, euid int, db UserDB) (*RunUser, error) {
	explicit := name != ""
	if !explicit {
		if euid != 0 {
			return nil, nil
		}
		name = DefaultRunAs
	}
	u, err := lookupRunUser(db, name)
	if err != nil {
		var unknown user.UnknownUserError
		if !explicit && errors.As(err, &unknown) {
			return nil, fmt.Errorf("%w: default user %q does not exist; create it or set %s=root to run the CI command as root", ErrRunAs, name, EnvRunAs)
		}
		return nil, err
	}
	if euid >= 0 && u.UID == uint32(euid) {
		return nil, nil
	}
	if euid != 0 {
		return nil, fmt.Errorf("%w: running the CI command as %q requires the agent to run as root", ErrRunAs, name)
	}
	return u, nil
}

func lookupRunUser(db UserDB, name string) (*RunUser, error) {
	u, err := db.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRunAs, err)
	}
	uid, err := parseID(u.Uid)
	if err != nil {
		return nil, fmt.Errorf("%w: %q uid: %w", ErrRunAs, name, err)
	}
	gid, err := parseID(u.Gid)
	if err != nil {
		return nil, fmt.Errorf("%w: %q gid: %w", ErrRunAs, name, err)
	}
	ids, err := db.GroupIDs(u)
	if err != nil {
		return nil, fmt.Errorf("%w: %q groups: %w", ErrRunAs, name, err)
	}
	groups := make([]uint32, 0, len(ids))
	for _, s := range ids {
		g, err := parseID(s)
		if err != nil {
			return nil, fmt.Errorf("%w: %q group: %w", ErrRunAs, name, err)
		}
		groups = append(groups, g)
	}
	return &RunUser{Name: u.Username, UID: uid, GID: gid, Groups: groups, Home: u.HomeDir}, nil
}

func parseID(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	return uint32(n), err
}

func userEnv(base []string, u *RunUser) []string {
	set := map[string]string{"USER": u.Name, "LOGNAME": u.Name}
	if u.Home != "" {
		set["HOME"] = u.Home
	}
	out := make([]string, 0, len(base)+len(set))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := set[k]; ok {
			continue
		}
		out = append(out, kv)
	}
	for _, k := range []string{"HOME", "USER", "LOGNAME"} {
		if v, ok := set[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func chownTree(dir string, uid, gid int) error {
	return walkRoot(dir, func(r *os.Root, name string) error { return r.Lchown(name, uid, gid) })
}

func walkRoot(dir string, fn func(r *os.Root, name string) error) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	defer func() { _ = root.Close() }()
	return fs.WalkDir(root.FS(), ".", func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		if err := fn(root, name); err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		return nil
	})
}
