package app

import (
	_ "embed"

	"naive-client/internal/uikit"
)

var (
	iconPlay        = uikit.IconPlay
	iconStop        = uikit.IconStop
	iconPlus        = uikit.IconPlus
	iconEdit        = uikit.IconEdit
	iconTrash       = uikit.IconTrash
	iconCopy        = uikit.IconCopy
	iconPaste       = uikit.IconPaste
	iconDownload    = uikit.IconDownload
	iconAlert       = uikit.IconAlert
	iconRefresh     = uikit.IconRefresh
	iconSettings    = uikit.IconSettings
	iconTerminal    = uikit.IconTerminal
	iconBolt        = uikit.IconBolt
	iconShield      = uikit.IconShield
	iconBrandLight  = uikit.IconBrandLight
	iconBrandDark   = uikit.IconBrandDark
	iconBrand       = uikit.IconBrand
	iconChevronDown = uikit.IconChevronDown
	iconChevronUp   = uikit.IconChevronUp
	iconClose       = uikit.IconClose
	iconList        = uikit.IconList
	iconInfo        = uikit.IconInfo
	iconMore        = uikit.IconMore

	iconNavDashboard    = uikit.IconNavDashboard
	iconNavNodes        = uikit.IconNavNodes
	iconNavRouting      = uikit.IconNavRouting
	iconNavInsights     = uikit.IconNavInsights
	iconNavTailnet      = uikit.IconNavTailnet
	iconNavCloudflare   = uikit.IconNavCloudflare
	iconNavSettings     = uikit.IconNavSettings
	iconSidebarCollapse = uikit.IconSidebarCollapse
	iconSidebarExpand   = uikit.IconSidebarExpand
	iconArrowLeft       = uikit.IconArrowLeft
	iconArrowUp         = uikit.IconArrowUp
	iconPin             = uikit.IconPin
	iconExpand          = uikit.IconExpand
	iconMinus           = uikit.IconMinus
	iconFitView         = uikit.IconFitView
	iconGlobe           = uikit.IconGlobe
	iconGripVertical    = uikit.IconGripVertical

	iconBrandFor = uikit.IconBrandFor
)

//go:embed tray/tray-template.png
var trayTemplateBuf []byte

//go:embed tray/tray.png
var trayColorBuf []byte

func trayIconBytes(template bool) []byte {
	if template {
		return trayTemplateBuf
	}
	return trayColorBuf
}
