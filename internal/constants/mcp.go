package constants

// JSON-RPC 2.0 and MCP protocol constants.
const (
	JSONRPCVersion     = "2.0"
	MCPProtocolVersion = "2024-11-05"

	MCPServerName    = AppName
	MCPServerVersion = "0.1.0"

	DefaultMCPCallTimeoutSeconds = 30
	DefaultMCPMaxLineBytes       = 16 * 1024 * 1024
)

// MCP JSON-RPC 2.0 method names.
const (
	MCPMethodInitialize  = "initialize"
	MCPMethodInitialized = "notifications/initialized"
	MCPMethodToolsList   = "tools/list"
	MCPMethodToolsCall   = "tools/call"
)

// JSON-RPC 2.0 standard error codes.
const (
	JSONRPCParseError     = -32700
	JSONRPCInvalidRequest = -32600
	JSONRPCMethodNotFound = -32601
	JSONRPCInvalidParams  = -32602
	JSONRPCInternalError  = -32603
)

// Core MCP tool names exposed by computer-voice-agent.
const (
	MCPToolShellRun              = "shell_run"
	MCPToolScreenCapture         = "screen_capture"
	MCPToolAccessibilityElements = "accessibility_elements"
	MCPToolInputClick            = "input_click"
	MCPToolInputType             = "input_type"
	MCPToolBrowserOpen           = "browser_open"
	MCPToolMemoryRecall          = "memory_recall"
)
