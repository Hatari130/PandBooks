// Package catalog defines the only data exchanged between the dedicated
// website view and the reader. It contains no account or browser state.
package catalog

import (
	"context"
	"errors"
	"fmt"
)

const (
	Removed     = "removed"
	Unavailable = "unavailable"
)

type Book struct {
	Availability string `json:"availability,omitempty"`
	Title        string `json:"title"`
	Author       string `json:"author,omitempty"`
	Year         string `json:"year,omitempty"`
	Publisher    string `json:"publisher,omitempty"`
	Language     string `json:"language,omitempty"`
	Format       string `json:"format,omitempty"`
	Size         string `json:"size,omitempty"`
	ISBN         string `json:"isbn,omitempty"`
	Cover        string `json:"cover,omitempty"`
	Description  string `json:"description,omitempty"`
	Path         string `json:"path,omitempty"`
}

type Page struct {
	Items []Book `json:"items"`
	Next  bool   `json:"next"`
}

type ReadFunc func(context.Context, string) (Page, error)

// Selection is the displayed edition, never an arbitrary URL or DOM selector.
type Selection struct {
	Title     string `json:"title"`
	Author    string `json:"author,omitempty"`
	Year      string `json:"year,omitempty"`
	Format    string `json:"format,omitempty"`
	ISBN      string `json:"isbn,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Size      string `json:"size,omitempty"`
	Language  string `json:"language,omitempty"`
}

type ResolveFunc func(context.Context, string, Selection) (string, error)

// The local server supplies a canonical book page, expected extension and a
// new private output file. The website never chooses the local path.
type DownloadFunc func(ctx context.Context, detail, format, destination string) (Book, error)

const MaxSourceBytes = 300 << 20

// Never include a remote reason phrase, title or request URL in an error.
type HTTPError int32

func (e HTTPError) Error() string {
	return fmt.Sprintf("网站返回 HTTP %d，暂时没有读到书目。请稍后重试或切换站点。", e)
}

var (
	ErrNoMatch       = errors.New("搜索结果已变化，找不到所选版本。请重新搜索后再试。")
	ErrNoLink        = errors.New("网站没有提供可识别的详情链接。请刷新书目或换一个版本。")
	ErrAmbiguous     = errors.New("找到多个匹配的版本或文件。请用 ISBN 重新搜索并确认格式。")
	ErrClosed        = errors.New("已取消本次操作。")
	ErrRemoved       = errors.New("网站已将此版本下架，无法从书目导入。")
	ErrUnavailable   = errors.New("网站已停用此版本的下载入口。")
	ErrOffer         = errors.New("未找到可用的下载入口。可查看详情，或用「添加书籍」打开已有的本地文件。")
	ErrDetailNetwork = errors.New("未能连接书目详情页，尚未请求下载。请稍后再试或切换站点。")
	ErrFileNetwork   = errors.New("文件服务器连接中断。请先查看网站下载记录，避免重复消耗额度。")
	ErrNoNavigation  = errors.New("已找到文件链接，但浏览器没有开始下载。请先核对网站下载记录。")
	ErrFilePage      = errors.New("网站返回了网页，没有提供可导入的附件。请核对下载记录和此版本的权限。")
	ErrAttachment    = errors.New("网站没有返回与所选入口一致的附件。请先核对网站下载记录，避免重复消耗额度。")
	ErrQuota         = errors.New("网站提示下载额度已用完，请等待额度恢复。")
	ErrTransfer      = errors.New("文件传输中断，请确认网站允许下载后重试。")
	ErrTooLarge      = errors.New("文件超过 300 MB，无法导入。")
	ErrInvalidFile   = errors.New("未收到有效的 PDF 或 EPUB，可能是网页、受保护文件或格式不符。")
	ErrWindow        = errors.New("书目服务暂时不可用，请重试或检查 WebView2 运行时。")
	ErrTimeout       = errors.New("等待网站响应超时，请重试或切换站点。")
	ErrDenied        = errors.New("网站暂时拒绝访问。请稍后重试或切换站点。")
	ErrNetwork       = errors.New("暂时无法连接 Z-Library，请稍后重试或切换站点。")
	ErrVerify        = errors.New("网站仍要求登录或验证。请检查站点和账号后再搜索。")
	ErrPage          = errors.New("未能识别此页的书目信息，请重试或切换站点。")
	ErrLimited       = errors.New("网站暂时限制了搜索频率，请稍后再试。")
)
