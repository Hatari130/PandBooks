package localocr

// Small WinRT binding for the built-in Windows.Media.Ocr engine. The interface
// IDs and slot order come from System32/WinMetadata. Keep every COM
// reference on the initialized OS thread, including while awaiting async work.
import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	com          = windows.NewLazySystemDLL("combase.dll")
	initialize   = com.NewProc("RoInitialize")
	uninitialize = com.NewProc("RoUninitialize")
	getFactory   = com.NewProc("RoGetActivationFactory")
	createString = com.NewProc("WindowsCreateString")
	deleteString = com.NewProc("WindowsDeleteString")
	stringData   = com.NewProc("WindowsGetStringRawBuffer")
	copyMemory   = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")
)

type object struct{ slots *[16]uintptr }

func check(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("Windows OCR 错误 0x%08X", uint32(hr))
	}
	return nil
}

func apartment() (func(), error) {
	runtime.LockOSThread()
	hr, _, _ := initialize.Call(1) // RO_INIT_MULTITHREADED
	if err := check(hr); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() { uninitialize.Call(); runtime.UnlockOSThread() }, nil
}

func factory(name, iid string) (*object, error) {
	guid, err := windows.GUIDFromString(iid)
	if err != nil {
		return nil, err
	}
	name16, err := windows.UTF16FromString(name)
	if err != nil {
		return nil, err
	}
	var h uintptr
	hr, _, _ := createString.Call(uintptr(unsafe.Pointer(&name16[0])), uintptr(len(name16)-1), uintptr(unsafe.Pointer(&h)))
	if err := check(hr); err != nil {
		return nil, err
	}
	defer deleteString.Call(h)
	var out *object
	hr, _, _ = getFactory.Call(h, uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&out)))
	return out, check(hr)
}

func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.slots[2], uintptr(unsafe.Pointer(o)))
	}
}

func (o *object) query(iid string) (*object, error) {
	guid, err := windows.GUIDFromString(iid)
	if err != nil {
		return nil, err
	}
	var out *object
	hr, _, _ := syscall.SyscallN(o.slots[0], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&out)))
	return out, check(hr)
}

// For WinRT methods with one trailing output object. Arguments are integers
// or interface pointers owned by the caller for the duration of this call.
//
//go:uintptrescapes
func (o *object) get(slot int, args ...uintptr) (*object, error) {
	var out *object
	// Pass the Go output pointer directly to SyscallN so it stays pinned
	// across stack growth and the transition into the native method.
	var hr uintptr
	switch len(args) {
	case 0:
		hr, _, _ = syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&out)))
	case 1:
		hr, _, _ = syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), args[0], uintptr(unsafe.Pointer(&out)))
	case 2:
		hr, _, _ = syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), args[0], args[1], uintptr(unsafe.Pointer(&out)))
	case 4:
		hr, _, _ = syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), args[0], args[1], args[2], args[3], uintptr(unsafe.Pointer(&out)))
	default:
		return nil, errors.New("不支持的系统 OCR 参数")
	}
	if err := check(hr); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

func (o *object) number(slot int) (uint32, error) {
	var n uint32
	hr, _, _ := syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&n)))
	return n, check(hr)
}

func (o *object) text(slot int) (string, error) {
	var h uintptr
	hr, _, _ := syscall.SyscallN(o.slots[slot], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&h)))
	if err := check(hr); err != nil {
		return "", err
	}
	if h == 0 {
		return "", nil
	}
	defer deleteString.Call(h)
	var n uint32
	ptr, _, _ := stringData.Call(h, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return "", nil
	}
	chars := make([]uint16, n)
	copyMemory.Call(uintptr(unsafe.Pointer(&chars[0])), ptr, uintptr(n)*2)
	return windows.UTF16ToString(chars), nil
}

// IVectorView<T>.Size / GetAt, releasing each item before reading the next.
func (o *object) each(fn func(*object) error) error {
	count, err := o.number(7)
	if err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		entry, err := o.get(6, uintptr(i))
		if err != nil {
			return err
		}
		err = fn(entry)
		entry.release()
		if err != nil {
			return err
		}
	}
	return nil
}

func (o *object) await(ctx context.Context) (*object, error) {
	info, err := o.query("{00000036-0000-0000-C000-000000000046}") // IAsyncInfo
	if err != nil {
		return nil, err
	}
	defer info.release()
	tick := time.NewTicker(12 * time.Millisecond)
	defer tick.Stop()
	for {
		status, err := info.number(7)
		if err != nil {
			return nil, err
		}
		switch status {
		case 1:
			return o.get(8) // IAsyncOperation<OcrResult>.GetResults
		case 2:
			return nil, context.Canceled
		case 3:
			code, err := info.number(8)
			if err != nil {
				return nil, err
			}
			if err := check(uintptr(code)); err != nil {
				return nil, err
			}
			return nil, errors.New("Windows 无法识别当前页")
		}
		select {
		case <-ctx.Done():
			syscall.SyscallN(info.slots[9], uintptr(unsafe.Pointer(info))) // Cancel
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}
