package constants

// OpenAI-compatible API endpoints and payload constants.
const (
	EndpointChatCompletions     = "/chat/completions"
	EndpointAudioTranscriptions = "/audio/transcriptions"
	EndpointAudioSpeech         = "/audio/speech"
	EndpointModels              = "/models"
	EndpointEmbeddings          = "/embeddings"

	DefaultLLMMaxAttempts = 3
	DefaultLLMRetryBaseMs = 200

	RoleSystem               = "system"
	RoleUser                 = "user"
	ContentTypeText          = "text"
	ContentTypeImageURL      = "image_url"
	ResponseFormatJSONSchema = "json_schema"
	SchemaAgentAction        = "agent_action"
	DataURLPNGPrefix         = "data:image/png;base64,"

	MultipartFieldFile     = "file"
	MultipartAudioFilename = "audio.wav"
	MultipartFieldModel    = "model"
	MultipartFieldLanguage = "language"

	TTSFormatWAV = "wav"
	TTSFormatPCM = "pcm"
)
