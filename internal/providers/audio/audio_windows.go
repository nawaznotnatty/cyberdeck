//go:build windows

package audio

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const (
	comSFalse         uint32 = 0x00000001
	comRPCChangedMode uint32 = 0x80010106
)

// Provider uses pure-Go Windows WASAPI (IAudioEndpointVolume + IAudioSessionManager2) with zero CGO.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	if _, err := p.State(context.Background()); err != nil {
		return providers.CapabilityInfo{Available: false, Backend: "wasapi-pure-go", Detail: err.Error()}
	}
	return providers.CapabilityInfo{Available: true, Backend: "wasapi-pure-go (IAudioEndpointVolume+IAudioSessionManager2)"}
}

// withCOM locks the calling goroutine to its OS thread, initializes COM once,
// handles S_FALSE and RPC_E_CHANGED_MODE safely, and balances CoUninitialize only
// when CoInitializeEx initialized/ref-counted COM on this call.
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	needUninit := false
	err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	if err == nil {
		needUninit = true
	} else {
		var oleErr *ole.OleError
		if !errors.As(err, &oleErr) {
			return err
		}
		switch uint32(oleErr.Code()) {
		case comSFalse:
			// Thread already initialized with COINIT_MULTITHREADED; COM incremented refcount.
			needUninit = true
		case comRPCChangedMode:
			// Thread already initialized with a different concurrency model (e.g. STA);
			// refcount was not incremented, so do not call CoUninitialize.
			needUninit = false
		default:
			return err
		}
	}
	if needUninit {
		defer ole.CoUninitialize()
	}
	return fn()
}

func withDefaultRenderDevice(fn func(mmd *wca.IMMDevice) error) error {
	return withCOM(func() error {
		var mmde *wca.IMMDeviceEnumerator
		if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &mmde); err != nil {
			return err
		}
		defer mmde.Release()

		var mmd *wca.IMMDevice
		if err := mmde.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &mmd); err != nil {
			return err
		}
		defer mmd.Release()
		return fn(mmd)
	})
}

func withEndpointVolume(fn func(aev *wca.IAudioEndpointVolume) error) error {
	return withDefaultRenderDevice(func(mmd *wca.IMMDevice) error {
		var aev *wca.IAudioEndpointVolume
		if err := mmd.Activate(wca.IID_IAudioEndpointVolume, wca.CLSCTX_ALL, nil, &aev); err != nil {
			return err
		}
		defer aev.Release()
		return fn(aev)
	})
}

func (p *Provider) State(ctx context.Context) (providers.AudioState, error) {
	_ = ctx
	var st providers.AudioState
	err := withDefaultRenderDevice(func(mmd *wca.IMMDevice) error {
		var aev *wca.IAudioEndpointVolume
		if err := mmd.Activate(wca.IID_IAudioEndpointVolume, wca.CLSCTX_ALL, nil, &aev); err != nil {
			return err
		}
		defer aev.Release()

		var vol float32
		if err := aev.GetMasterVolumeLevelScalar(&vol); err != nil {
			return err
		}
		var muted bool
		if err := aev.GetMute(&muted); err != nil {
			return err
		}
		st.MasterVolume = float64(vol)
		st.MasterMuted = muted
		st.OutputDevice = "Default Render Endpoint"

		// Enumerate per-app sessions best-effort via IAudioSessionManager2 on the same COM apartment.
		var mgr2 *wca.IAudioSessionManager2
		if err := mmd.Activate(wca.IID_IAudioSessionManager2, wca.CLSCTX_ALL, nil, &mgr2); err == nil {
			defer mgr2.Release()
			var enum *wca.IAudioSessionEnumerator
			if err := mgr2.GetSessionEnumerator(&enum); err == nil {
				defer enum.Release()
				var count int
				if err := enum.GetCount(&count); err == nil {
					for i := 0; i < count; i++ {
						var ctrl *wca.IAudioSessionControl
						if err := enum.GetSession(i, &ctrl); err != nil {
							continue
						}
						var name string
						_ = ctrl.GetDisplayName(&name)
						if name == "" {
							name = fmt.Sprintf("Session %d", i)
						}
						var level float32
						var m bool
						if disp, qErr := ctrl.QueryInterface(wca.IID_ISimpleAudioVolume); qErr == nil && disp != nil {
							sv := (*wca.ISimpleAudioVolume)(unsafe.Pointer(disp))
							_ = sv.GetMasterVolume(&level)
							_ = sv.GetMute(&m)
							sv.Release()
						}
						ctrl.Release()
						st.Apps = append(st.Apps, providers.AudioApp{
							ID: fmt.Sprintf("%d", i), Name: name, Volume: float64(level), Muted: m,
						})
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return st, err
	}
	return st, nil
}

func (p *Provider) SetMasterVolume(ctx context.Context, vol float64) error {
	_ = ctx
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}
	return withEndpointVolume(func(aev *wca.IAudioEndpointVolume) error {
		return aev.SetMasterVolumeLevelScalar(float32(vol), nil)
	})
}

func (p *Provider) SetMasterMute(ctx context.Context, muted bool) error {
	_ = ctx
	return withEndpointVolume(func(aev *wca.IAudioEndpointVolume) error {
		return aev.SetMute(muted, nil)
	})
}

func (p *Provider) SetAppVolume(ctx context.Context, appID string, vol float64) error {
	_ = ctx
	_ = appID
	_ = vol
	return errors.New("per-app WASAPI write requires session GUID binding")
}

func (p *Provider) SetAppMute(ctx context.Context, appID string, muted bool) error {
	_ = ctx
	_ = appID
	_ = muted
	return errors.New("per-app WASAPI mute requires session GUID binding")
}
