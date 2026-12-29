package storage

import "time"

// ProviderPreset is shared by the desktop form and the translation dispatcher.
// TranslationOnly services accept text, never prompts or chat history.
type ProviderPreset struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	BaseURL         string `json:"baseUrl"`
	Model           string `json:"model"`
	TranslationOnly bool   `json:"translationOnly,omitempty"`
	IDLabel         string `json:"idLabel,omitempty"`
	KeyLabel        string `json:"keyLabel,omitempty"`
	Region          string `json:"region,omitempty"`
	Guide           string `json:"guide,omitempty"`
	Hint            string `json:"hint,omitempty"`
}

type CLIModelOption struct {
	ID          string `json:"id"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

type DetectedCLI struct {
	Key          string           `json:"key"`
	Name         string           `json:"name"`
	Command      string           `json:"command"`
	Path         string           `json:"path,omitempty"`
	Installed    bool             `json:"installed"`
	Hint         string           `json:"hint"`
	DefaultModel string           `json:"defaultModel,omitempty"`
	Models       []CLIModelOption `json:"models,omitempty"`
}

type AppSettings struct {
	EngineMode      string                `json:"engineMode"`  // "api" | "cli", "off" until a service is chosen
	CLIProvider     string                `json:"cliProvider"` // built-in CLI key or "custom"
	CLICommand      string                `json:"cliCommand"`  // optional custom path or command template
	CLIModel        string                `json:"cliModel"`    // optional model override
	Provider        string                `json:"provider"`
	BaseURL         string                `json:"baseUrl"`
	APIKey          string                `json:"apiKey"`
	APIProfiles     map[string]APIProfile `json:"apiProfiles,omitempty"`
	APIID           string                `json:"apiId,omitempty"`
	APIRegion       string                `json:"apiRegion,omitempty"`
	APISourceLang   string                `json:"apiSourceLang,omitempty"`
	Model           string                `json:"model"`
	TargetLang      string                `json:"targetLang"`
	StylePreset     string                `json:"stylePreset"` // "academic" | "literary" | "concise" | "custom"
	CustomPrompt    string                `json:"customPrompt"`
	Concurrency     int                   `json:"concurrency"`
	BatchMaxChars   int                   `json:"batchMaxChars"`
	Temperature     float64               `json:"temperature"`
	PaddleToken     string                `json:"paddleToken"`
	PaddleModel     string                `json:"paddleModel"`
	ExportsDir      string                `json:"exportsDir,omitempty"`
	Theme           string                `json:"theme"`     // "light" | "dark"
	EInk            bool                  `json:"eInk"`      // optional grayscale display, independent of theme
	ShelfView       string                `json:"shelfView"` // "covers" | "list"
	ShelfSort       string                `json:"shelfSort"` // "added" | "read" | "title"
	ZLibrarySite    string                `json:"zLibrarySite"`
	HomeOnLaunch    bool                  `json:"homeOnLaunch"`
	MinimizeToTray  bool                  `json:"minimizeToTray"` // minimize to tray when closing during active job
	DisabledPlugins []string              `json:"disabledPlugins,omitempty"`
}

type GlossaryEntry struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Note   string `json:"note,omitempty"`
}

// SourceRect marks a paragraph fragment on the physical PDF page, in
// ten-thousandths of the rendered width and height, measured from top left.
type SourceRect struct {
	Page   int `json:"page"`
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

type Block struct {
	ID          string       `json:"id"`
	Type        string       `json:"type"` // "heading" | "paragraph" | "blockquote" | "footnote" | "image" | "hr"
	Level       int          `json:"level,omitempty"`
	Orig        string       `json:"orig"`
	Extracted   string       `json:"extracted,omitempty"` // Original extraction before a reader correction.
	SourcePage  int          `json:"sourcePage,omitempty"`
	SourceEnd   int          `json:"sourceEnd,omitempty"`
	SourceRects []SourceRect `json:"sourceRects,omitempty"`
	Zh          string       `json:"zh"`
	Status      string       `json:"status"` // "pending" | "translating" | "done" | "edited" | "error"
	Error       string       `json:"error,omitempty"`
	ImgFile     string       `json:"imgFile,omitempty"`
	CaptionOrig string       `json:"captionOrig,omitempty"`
	CaptionZh   string       `json:"captionZh,omitempty"`
}

type ChapterSummary struct {
	CorrectedCount  int    `json:"correctedCount,omitempty"`
	Revision        string `json:"revision,omitempty"`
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
	ExtractedTitle string  `json:"extractedTitle,omitempty"`
	TitleEdited    bool    `json:"titleEdited,omitempty"`
	Number         int     `json:"number"`
	TitleOrig      string  `json:"titleOrig"`
	TitleZh        string  `json:"titleZh"`
	StartPage      int     `json:"startPage,omitempty"`
	EndPage        int     `json:"endPage,omitempty"`
	Blocks         []Block `json:"blocks"`
}

const CurrentEPUBParserVersion = 2

type BookProject struct {
	ParseRevision   string           `json:"parseRevision,omitempty"`
	ID              string           `json:"id"`
	TitleOrig       string           `json:"titleOrig"`
	TitleZh         string           `json:"titleZh"`
	Author          string           `json:"author"`
	SourceLang      string           `json:"sourceLang"`   // "auto" | "zh" | "en" | "ja" | "fr" | "de"
	SourceFormat    string           `json:"sourceFormat"` // "pdf" | "epub"
	SourceFileName  string           `json:"sourceFileName"`
	ZLibraryID      string           `json:"zLibraryId,omitempty"`
	ExtractMode     string           `json:"extractMode"` // "pdf_local" | "scan_local" | "paddle_ocr" | "epub"
	OCRPages        int              `json:"ocrPages,omitempty"`
	ForceScan       bool             `json:"forceScan,omitempty"` // Explicitly ignore the PDF text layer on reparse.
	UnreadPages     []int            `json:"unreadPages,omitempty"`
	ParserVersion   int              `json:"parserVersion,omitempty"`
	PageCount       int              `json:"pageCount"`
	HasCover        bool             `json:"hasCover"`
	SpreadSplit     bool             `json:"spreadSplit"`
	SinglePage      bool             `json:"singlePage,omitempty"` // Bypass spread inference for landscape single pages.
	ParseStatus     string           `json:"parseStatus"`          // "uploading" | "parsing_local" | "ocr_running" | "ready" | "error"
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
