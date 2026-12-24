package constants

// Screen capture, perceptual diff, and SoM annotation defaults.
const (
	DefaultScreenshotMaxWidth = 1280
	DefaultDiffThumbSize      = 32
	DefaultDiffPixelDelta     = 12
	DefaultDiffThreshold      = 0.02
	DefaultSoMGridStep        = 200
)

// AT-SPI D-Bus service, object path, and interface constants.
const (
	ATSPIBusName             = "org.a11y.Bus"
	ATSPIBusPath             = "/org/a11y/bus"
	ATSPIBusInterface        = "org.a11y.Bus"
	ATSPIRegistryName        = "org.a11y.atspi.Registry"
	ATSPIRootPath            = "/org/a11y/atspi/accessible/root"
	ATSPIAccessibleInterface = "org.a11y.atspi.Accessible"
	ATSPIComponentInterface  = "org.a11y.atspi.Component"
	ATSPIPropChildCount      = "org.a11y.atspi.Accessible.ChildCount"
	ATSPIPropName            = "org.a11y.atspi.Accessible.Name"
)

// X11 atom names for active window and clipboard inspection.
const (
	AtomNetActiveWindow   = "_NET_ACTIVE_WINDOW"
	AtomNetWMName         = "_NET_WM_NAME"
	AtomWMName            = "WM_NAME"
	AtomWMClass           = "WM_CLASS"
	AtomUTF8String        = "UTF8_STRING"
	AtomClipboard         = "CLIPBOARD"
	AtomPrimary           = "PRIMARY"
	ClipboardPropertyName = "CVA_CLIPBOARD"
)
