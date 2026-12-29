package translator

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type configurationError struct{ error }

func isConfigurationError(err error) bool {
	var problem configurationError
	return errors.As(err, &problem)
}

// Provider diagnostics may echo the request body, signed query or API key.
// Only return stable status information to the UI and persistent job log.
func responseError(code int, _ []byte) error {
	var message string
	switch code {
	case 400, 422:
		message = "请检查语言、参数、模型或部署名称"
	case 401, 403:
		message = "请核对密钥、区域和服务权限"
	case 402, 456:
		message = "额度不足，请检查服务商的用量与余额"
	case 404, 405:
		message = "请检查接口地址、模型名称和服务版本"
	case 413:
		message = "单次文本过长，请调低单批字数"
	case 429:
		message = "请求过于频繁或额度不足，请稍后续译"
	default:
		switch {
		case code >= 300 && code < 400:
			message = "服务返回跳转，请改填最终接口地址"
		case code >= 500:
			message = "服务暂时不可用，请稍后续译"
		default:
			message = "请检查翻译接口"
		}
	}
	problem := fmt.Errorf("API %d · %s", code, message)
	if code >= 300 && code < 500 {
		return configurationError{problem}
	}
	return problem
}

func checkFinishReason(reason string) error {
	switch reason {
	case "", "stop", "end_turn":
		return nil
	case "length", "max_tokens":
		return errors.New("模型输出达到长度上限，未保存截断的译文，请减小批次或增加模型输出上限")
	default:
		return fmt.Errorf("模型未正常完成输出 (%s)", reason)
	}
}

// readChatStream only promotes a draft after a terminal event. EOF by itself
// does not prove a complete response, even when it falls on an SSE boundary.
func readChatStream(r io.Reader, onDelta func(string)) (string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 32*1024), 2*1024*1024)
	var text strings.Builder
	var lastEmit time.Time
	finished := false
	for scanner.Scan() {
		ln := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(ln, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			finished = true
			break
		}
		var chunk struct {
			Error   *struct{ Message string }
			Choices []struct {
				Delta        struct{ Content string }
				FinishReason string `json:"finish_reason"`
			}
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return "", fmt.Errorf("流式响应数据不完整: %w", err)
		}
		if chunk.Error != nil {
			return "", errors.New("服务返回流式错误，未保存不完整译文")
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if err := checkFinishReason(choice.FinishReason); err != nil {
			return "", err
		}
		if choice.Delta.Content != "" {
			text.WriteString(choice.Delta.Content)
			if time.Since(lastEmit) >= 120*time.Millisecond {
				lastEmit = time.Now()
				onDelta(text.String())
			}
		}
		if choice.FinishReason != "" {
			finished = true
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("读取流式响应失败: %w", err)
	}
	if !finished {
		return "", errors.New("流式响应中断，未保存不完整译文")
	}
	final := strings.TrimSpace(text.String())
	if final == "" {
		return "", errors.New("流式响应返回为空")
	}
	onDelta(final)
	return final, nil
}
