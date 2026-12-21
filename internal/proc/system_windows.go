package proc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func system() Table { return windowsTable{} }

// windowsTable lists processes with a snapshot and reads the arguments and the environment of each
// from its memory, since Windows has no call that returns them.
type windowsTable struct{}

// rootPID stands for "no parent left". Process ids are multiples of four, so it is never a real one.
const rootPID = 1

func snapshot() ([]windows.ProcessEntry32, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("process snapshot: %w", err)
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var out []windows.ProcessEntry32
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		out = append(out, e)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("process snapshot: %w", err)
	}
	return out, nil
}

func (windowsTable) List() ([]Proc, error) {
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("current user: %w", err)
	}
	ents, err := snapshot()
	if err != nil {
		return nil, err
	}
	var out []Proc
	for _, e := range ents {
		if e.ProcessID == 0 {
			continue
		}
		p := Proc{PID: int(e.ProcessID), PPID: int(e.ParentProcessID), Argv: []string{windows.UTF16ToString(e.ExeFile[:])}}
		// One that cannot be opened stays in the list by its name: it can be a claude of this user that
		// runs as administrator.
		if mine, known := ownedBy(e.ProcessID, me.User.Sid); known && !mine {
			continue
		}
		if m, err := readMemory(e.ProcessID, false); err == nil {
			p.Exe = m.exe
			if len(m.argv) > 0 {
				p.Argv = m.argv
			}
		}
		if isElectron(p.Exe) {
			continue // the desktop app is also called claude.exe
		}
		out = append(out, p)
	}
	return out, nil
}

func isElectron(exe string) bool {
	if exe == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(exe), "resources", "app.asar"))
	return err == nil
}

func ownedBy(pid uint32, user *windows.SID) (mine, known bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, false
	}
	defer windows.CloseHandle(h)
	var t windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t); err != nil {
		return false, false
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return false, false
	}
	return windows.EqualSid(u.User.Sid, user), true
}

func (windowsTable) Environ(pid int) (map[string]string, error) {
	m, err := readMemory(uint32(pid), true)
	if err != nil {
		return nil, fmt.Errorf("environment of %d: %w", pid, err)
	}
	return ParseEnvironUTF16(m.env), nil
}

// Parent follows the chain to a parent that is gone, or whose id a newer process has taken.
func (windowsTable) Parent(pid int) (int, error) {
	ents, err := snapshot()
	if err != nil {
		return 0, err
	}
	parent := map[uint32]uint32{}
	for _, e := range ents {
		parent[e.ProcessID] = e.ParentProcessID
	}
	pp, ok := parent[uint32(pid)]
	if !ok {
		return 0, fmt.Errorf("process %d is gone", pid)
	}
	if _, alive := parent[pp]; !alive || pp == 0 || uint32(pid) == pp {
		return rootPID, nil
	}
	child, cok := started(uint32(pid))
	par, pok := started(pp)
	if cok && pok && par > child {
		return rootPID, nil
	}
	return int(pp), nil
}

func started(pid uint32) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var c, x, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &x, &k, &u); err != nil {
		return 0, false
	}
	return c.Nanoseconds(), true
}

type memory struct {
	exe  string
	argv []string
	env  []uint16
}

// maxEnv bounds what is read of a process. Windows allows 32767 characters for one variable.
const maxEnv = 16 << 20

func readMemory(pid uint32, env bool) (*memory, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	// The layout read here is that of a process of the same word size as this one.
	var self, other bool
	if windows.IsWow64Process(windows.CurrentProcess(), &self) != nil || windows.IsWow64Process(h, &other) != nil || self != other {
		return nil, errors.ErrUnsupported
	}
	var info windows.PROCESS_BASIC_INFORMATION
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return nil, err
	}
	var peb windows.PEB
	if err := readStruct(h, uintptr(unsafe.Pointer(info.PebBaseAddress)), unsafe.Pointer(&peb), unsafe.Sizeof(peb)); err != nil {
		return nil, err
	}
	var params windows.RTL_USER_PROCESS_PARAMETERS
	if err := readStruct(h, uintptr(unsafe.Pointer(peb.ProcessParameters)), unsafe.Pointer(&params), unsafe.Sizeof(params)); err != nil {
		return nil, err
	}
	m := &memory{}
	if env {
		size := params.EnvironmentSize
		if size == 0 || size > maxEnv {
			return nil, errors.ErrUnsupported
		}
		m.env = make([]uint16, size/2)
		return m, readStruct(h, uintptr(params.Environment), unsafe.Pointer(&m.env[0]), uintptr(len(m.env)*2))
	}
	exe, err := readString(h, params.ImagePathName)
	if err != nil {
		return nil, err
	}
	line, err := readString(h, params.CommandLine)
	if err != nil {
		return nil, err
	}
	m.exe = exe
	m.argv, err = windows.DecomposeCommandLine(line)
	return m, err
}

func readString(h windows.Handle, s windows.NTUnicodeString) (string, error) {
	if s.Length < 2 {
		return "", nil
	}
	b := make([]uint16, s.Length/2)
	if err := readStruct(h, uintptr(unsafe.Pointer(s.Buffer)), unsafe.Pointer(&b[0]), uintptr(len(b)*2)); err != nil {
		return "", err
	}
	return string(utf16.Decode(b)), nil
}

func readStruct(h windows.Handle, addr uintptr, to unsafe.Pointer, size uintptr) error {
	var n uintptr
	if err := windows.ReadProcessMemory(h, addr, (*byte)(to), size, &n); err != nil {
		return err
	}
	if n != size {
		return errors.New("short read")
	}
	return nil
}
