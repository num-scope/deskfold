package services

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var tcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
var memoryInfo = kernel.NewProc("K32GetProcessMemoryInfo")

// TCP_TABLE_OWNER_PID_LISTENER returns only the listening sockets, with
// the local port in network byte order and the owning PID in host order.
func listeners(ctx context.Context, visit func(int, uintptr)) error {
	for _, family := range []struct{ af, row, port int }{{windows.AF_INET, 24, 8}, {windows.AF_INET6, 56, 20}} {
		size := uint32(4096)
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if size > 64<<20 || size < 4 {
				return fmt.Errorf("无法读取本机端口表")
			}
			data := make([]byte, size)
			result, _, _ := tcpTable.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family.af), 3, 0)
			if result == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
				continue
			}
			if result == uintptr(windows.ERROR_NOT_SUPPORTED) && family.af == windows.AF_INET6 {
				break
			}
			if result != 0 {
				return fmt.Errorf("无法检查监听端口：%w", windows.Errno(result))
			}
			n := int(binary.LittleEndian.Uint32(data))
			if n > (len(data)-4)/family.row {
				return fmt.Errorf("无效的本机端口表")
			}
			for i := range n {
				row := data[4+i*family.row:]
				visit(int(binary.BigEndian.Uint16(row[family.port:])), uintptr(binary.LittleEndian.Uint32(row[family.row-4:])))
			}
			break
		}
	}
	return nil
}

func hasListener(ctx context.Context, port int) (bool, error) {
	busy := false
	err := listeners(ctx, func(p int, _ uintptr) { busy = busy || p == port })
	return busy, err
}

func ports(ctx context.Context, groups map[int]*processGroup) map[int][]int {
	owners := map[uintptr]int{}
	for id, group := range groups {
		ids, _ := group.members()
		for _, pid := range ids {
			owners[pid] = id
		}
	}
	out := map[int][]int{}
	if err := listeners(ctx, func(port int, pid uintptr) {
		if id, ok := owners[pid]; ok && !slices.Contains(out[id], port) {
			out[id] = append(out[id], port)
		}
	}); err != nil {
		return nil
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out
}

func sampleUsage(ctx context.Context, groups map[int]*processGroup, byGroup map[int]string, states map[string]Status) {
	for id, group := range groups {
		st := states[byGroup[id]]
		ids, _ := group.members()
		for _, pid := range ids {
			if ctx.Err() != nil {
				return
			}
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
			if err != nil {
				continue
			}
			var mem struct {
				Size, Faults     uint32
				Peak, WorkingSet uintptr
				Other            [6]uintptr
			}
			mem.Size = uint32(unsafe.Sizeof(mem))
			if ok, _, _ := memoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size)); ok != 0 {
				st.RSS += int(mem.WorkingSet / 1024)
			}
			windows.CloseHandle(h)
		}
		group.mu.Lock()
		var accounting struct {
			User, Kernel, PeriodUser, PeriodKernel int64
			Counts                                 [4]uint32
		}
		if group.job != 0 && windows.QueryInformationJobObject(group.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil) == nil {
			now := time.Now()
			ticks := accounting.User + accounting.Kernel
			if elapsed := now.Sub(group.lastTime); elapsed > 0 {
				st.CPU = float64(ticks-group.cpuTicks) * 10000 / float64(elapsed)
			}
			group.cpuTicks, group.lastTime = ticks, now
		}
		group.mu.Unlock()
		states[byGroup[id]] = st
	}
}
