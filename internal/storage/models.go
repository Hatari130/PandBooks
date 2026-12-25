package storage

import "time"

type ProviderPreset struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
}

type DetectedCLI struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Command   string `json:"command"`
	Path      string `json:"path,omitempty"`
	Installed bool   `json:"installed"`
	Hint      string `json:"hint"`
}

type AppSettings struct {
	EngineMode     string  `json:"engineMode"`  // "cli" | "api"
	CLIProvider    string  `json:"cliProvider"` // "claude" | "codex" | "gemini" | "opencode" | "custom"
	CLICommand     string  `json:"cliCommand"`  // optional custom path or command template
	CLIModel       string  `json:"cliModel"`    // optional model override
	Provider       string  `json:"provider"`
	BaseURL        string  `json:"baseUrl"`
	APIKey         string  `json:"apiKey"`
	Model          string  `json:"model"`
	TargetLang     string  `json:"targetLang"`
	StylePreset    string  `json:"stylePreset"` // "academic" | "literary" | "concise" | "custom"
	CustomPrompt   string  `json:"customPrompt"`
	Concurrency    int     `json:"concurrency"`
	BatchMaxChars  int     `json:"batchMaxChars"`
	Temperature    float64 `json:"temperature"`
	PaddleToken    string  `json:"paddleToken"`
	PaddleModel    string  `json:"paddleModel"`
	ExportsDir     string  `json:"exportsDir,omitempty"`
	Theme          string  `json:"theme"`          // "light" | "dark"
	MinimizeToTray bool    `json:"minimizeToTray"` // minimize to tray when closing during active job
}

type GlossaryEntry struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Note   string `json:"note,omitempty"`
}

type Block struct {
	ID          string `json:"id"`
	Type        string `json:"type"` // "heading" | "paragraph" | "blockquote" | "image" | "hr"
	Level       int    `json:"level,omitempty"`
	Orig        string `json:"orig"`
	Zh          string `json:"zh"`
	Status      string `json:"status"` // "pending" | "translating" | "done" | "edited" | "error"
	Error       string `json:"error,omitempty"`
	ImgFile     string `json:"imgFile,omitempty"`
	CaptionOrig string `json:"captionOrig,omitempty"`
	CaptionZh   string `json:"captionZh,omitempty"`
}

type ChapterSummary struct {
	Number          int    `json:"number"`
	TitleOrig       string `json:"titleOrig"`
	TitleZh         string `json:"titleZh"`
	StartPage       int    `json:"startPage,omitempty"`
	EndPage         int    `json:"endPage,omitempty"`
	TotalBlocks     int    `json:"totalBlocks"`
	TranslatedCount int    `json:"translatedCount"`
	ErrorCount      int    `json:"errorCount"`
	OrigChars       int    `json:"origChars"`
	ZhChars         int    `json:"zhChars"`
}

type Chapter struct {
	Number    int     `json:"number"`
	TitleOrig string  `json:"titleOrig"`
	TitleZh   string  `json:"titleZh"`
	StartPage int     `json:"startPage,omitempty"`
	EndPage   int     `json:"endPage,omitempty"`
	Blocks    []Block `json:"blocks"`
}

const CurrentEPUBParserVersion = 2

type BookProject struct {
	ID              string           `json:"id"`
	TitleOrig       string           `json:"titleOrig"`
	TitleZh         string           `json:"titleZh"`
	Author          string           `json:"author"`
	SourceLang      string           `json:"sourceLang"` // "auto" | "en" | "ja" | "fr" | "de"
	SourceFormat    string           `json:"sourceFormat"` // "pdf" | "epub"
	SourceFileName  string           `json:"sourceFileName"`
	ExtractMode     string           `json:"extractMode"` // "pdf_local" | "paddle_ocr" | "epub"
	ParserVersion   int              `json:"parserVersion,omitempty"`
	PageCount       int              `json:"pageCount"`
	HasCover        bool             `json:"hasCover"`
	SpreadSplit     bool             `json:"spreadSplit"`
	ParseStatus     string           `json:"parseStatus"` // "uploading" | "parsing_local" | "ocr_running" | "ready" | "error"
	ParseMessage    string           `json:"parseMessage,omitempty"`
	OCRJobID        string           `json:"ocrJobId,omitempty"`
	TotalBlocks     int              `json:"totalBlocks"`
	TranslatedCount int              `json:"translatedCount"`
	OrigChars       int              `json:"origChars"`
	ZhChars         int              `json:"zhChars"`
	Chapters        []ChapterSummary `json:"chapters"`
	Glossary        []GlossaryEntry  `json:"glossary"`
	CreatedAt       time.Time        `json:"createdAt"`
	UpdatedAt       time.Time        `json:"updatedAt"`
}

type QAIssue struct {
	ChapterNum int    `json:"chapterNum"`
	BlockID    string `json:"blockId,omitempty"`
	Severity   string `json:"severity"` // "hard" | "warn"
	Message    string `json:"message"`
}

type QAReport struct {
	BookID          string    `json:"bookId"`
	TotalBlocks     int       `json:"totalBlocks"`
	TranslatedCount int       `json:"translatedCount"`
	Untranslated    int       `json:"untranslated"`
	GlossaryHits    int       `json:"glossaryHits"`
	HardCount       int       `json:"hardCount"`
	WarnCount       int       `json:"warnCount"`
	Issues          []QAIssue `json:"issues"`
}
