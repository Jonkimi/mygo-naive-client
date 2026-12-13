package app

import "github.com/egoist/mygo/ui"

// tailnetUIState owns all reactive UI signals for the Tailnet page controls.
// Signals are synced from PersistedState via syncFromState().
type tailnetUIState struct {
	modeIdx       *ui.Signal[int]
	exposeMixed   *ui.Signal[bool]
	advertiseExit *ui.Signal[bool]
	acceptRoutes  *ui.Signal[bool]
	controlURL    *ui.Signal[string]
	hostname      *ui.Signal[string]
	authKey       *ui.Signal[string]
}

func newTailnetUIState(st PersistedState) *tailnetUIState {
	return &tailnetUIState{
		modeIdx:       ui.NewSignal(tailnetModeToIndex(st.TailnetEnabled, st.TailnetMode)),
		exposeMixed:   ui.NewSignal(st.TailnetExposeMixedPort),
		advertiseExit: ui.NewSignal(st.TailnetAdvertiseExit),
		acceptRoutes:  ui.NewSignal(st.TailnetAcceptRoutes),
		controlURL:    ui.NewSignal(st.TailnetControlURL),
		hostname:      ui.NewSignal(st.TailnetHostname),
		authKey:       ui.NewSignal(st.TailnetAuthKey),
	}
}

func (s *tailnetUIState) syncFromState(st PersistedState) {
	s.modeIdx.Set(tailnetModeToIndex(st.TailnetEnabled, st.TailnetMode))
	s.exposeMixed.Set(st.TailnetExposeMixedPort)
	s.advertiseExit.Set(st.TailnetAdvertiseExit)
	s.acceptRoutes.Set(st.TailnetAcceptRoutes)
	s.controlURL.Set(st.TailnetControlURL)
	s.hostname.Set(st.TailnetHostname)
	s.authKey.Set(st.TailnetAuthKey)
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
