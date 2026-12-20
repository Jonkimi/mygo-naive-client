package app

import "github.com/egoist/mygo/ui"

// tailnetUIState owns all reactive UI signals and stores for the Tailnet domain.
// Signals and Stores are the single source of truth — hydrated from PersistedState
// only via syncFromState() on load or test replacement.
type tailnetUIState struct {
	enabled         *ui.Signal[bool]
	mode            *ui.Signal[string]
	modeIdx         *ui.Signal[int]
	exposeMixed     *ui.Signal[bool]
	advertiseExit   *ui.Signal[bool]
	acceptRoutes    *ui.Signal[bool]
	exitNode        *ui.Signal[string]
	controlURL      *ui.Signal[string]
	hostname        *ui.Signal[string]
	authKey         *ui.Signal[string]
	advertiseRoutes *ui.Store[[]string]
}

func newTailnetUIState(st PersistedState) *tailnetUIState {
	return &tailnetUIState{
		enabled:         ui.NewSignal(st.TailnetEnabled),
		mode:            ui.NewSignal(st.TailnetMode),
		modeIdx:         ui.NewSignal(tailnetModeToIndex(st.TailnetEnabled, st.TailnetMode)),
		exposeMixed:     ui.NewSignal(st.TailnetExposeMixedPort),
		advertiseExit:   ui.NewSignal(st.TailnetAdvertiseExit),
		acceptRoutes:    ui.NewSignal(st.TailnetAcceptRoutes),
		exitNode:        ui.NewSignal(st.TailnetExitNode),
		controlURL:      ui.NewSignal(st.TailnetControlURL),
		hostname:        ui.NewSignal(st.TailnetHostname),
		authKey:         ui.NewSignal(st.TailnetAuthKey),
		advertiseRoutes: ui.NewStore(append([]string(nil), st.TailnetAdvertiseRoutes...)),
	}
}

func (s *tailnetUIState) syncFromState(st PersistedState) {
	s.enabled.Set(st.TailnetEnabled)
	s.mode.Set(st.TailnetMode)
	s.modeIdx.Set(tailnetModeToIndex(st.TailnetEnabled, st.TailnetMode))
	s.exposeMixed.Set(st.TailnetExposeMixedPort)
	s.advertiseExit.Set(st.TailnetAdvertiseExit)
	s.acceptRoutes.Set(st.TailnetAcceptRoutes)
	s.exitNode.Set(st.TailnetExitNode)
	s.controlURL.Set(st.TailnetControlURL)
	s.hostname.Set(st.TailnetHostname)
	s.authKey.Set(st.TailnetAuthKey)
	reconcileStringStore(s.advertiseRoutes, st.TailnetAdvertiseRoutes)
}

func tailnetModeToIndex(enabled bool, mode string) int {
	if !enabled {
		return 3
	}
	switch mode {
	case "auto":
		return 0
	case "host":
		return 1
	case "embedded":
		return 2
	case "off":
		return 3
	default:
		return 0
	}
}
