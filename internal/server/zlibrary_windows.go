package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bookpress/internal/catalog"
	"bookpress/internal/storage"
)

func (s *Server) catalogHandler(client *http.Client) http.HandlerFunc {
	active := make(chan struct{}, 2)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if s.baseURL == "" || r.Header.Get("Origin") != s.baseURL || r.Header.Get("X-PandBooks-Action") != "zlibrary-search" {
			writeErr(w, http.StatusForbidden, errors.New("请在阅读器中操作"))
			return
		}
		var req struct {
			Action    string             `json:"action"`
			Site      string             `json:"site"`
			Query     string             `json:"query"`
			Page      int                `json:"page"`
			Path      string             `json:"path"`
			Selection *catalog.Selection `json:"selection"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
			!slices.Contains(storage.ZLibrarySites(), req.Site) || req.Page < 0 || req.Page > 100 || (req.Action == "resolve") != (req.Selection != nil) {
			writeErr(w, http.StatusBadRequest, errors.New("无效的 Z-Library 搜索请求"))
			return
		}
		if req.Page == 0 {
			req.Page = 1
		}
		var link string
		switch req.Action {
		case "login":
			if req.Query != "" || req.Path != "" || req.Page != 1 {
				writeErr(w, http.StatusBadRequest, errors.New("登录只能从所选站点首页开始"))
				return
			}
			link = "https://" + req.Site + "/"
		case "detail":
			path := zDetailPath(req.Path, req.Site)
			if path == "" || path != req.Path || req.Query != "" || req.Page != 1 {
				writeErr(w, http.StatusBadRequest, errors.New("无效的书目地址"))
				return
			}
			link = "https://" + req.Site + path
		case "search", "browse", "resolve":
			q := strings.TrimSpace(req.Query)
			if req.Path != "" || q == "" || strings.IndexFunc(q, unicode.IsControl) >= 0 || utf8.RuneCountInString(q) > 160 {
				writeErr(w, http.StatusBadRequest, errors.New("请输入 1 到 160 个字符的书名、作者或 ISBN"))
				return
			}
			link = zSearchURL(req.Site, q, req.Page)
			if req.Action == "resolve" {
				s.resolveCatalogPath(w, r, link, req.Site, *req.Selection)
				return
			}
			if req.Action == "search" {
				select {
				case active <- struct{}{}:
					defer func() { <-active }()
				default:
					writeErr(w, http.StatusTooManyRequests, errors.New("已有搜索进行中，请稍后重试"))
					return
				}
				results, err := fetchZResults(r.Context(), client, link, req.Site, req.Page)
				if err != nil {
					writeErr(w, http.StatusBadGateway, err)
					return
				}
				writeJSON(w, http.StatusOK, results)
				return
			}
		default:
			writeErr(w, http.StatusBadRequest, errors.New("无效的搜索操作"))
			return
		}
		if req.Action == "browse" || req.Action == "detail" {
			s.readCatalogPage(w, r, link, req.Site, req.Path, req.Page)
			return
		}
		if s.openCatalog == nil || s.openCatalog(link) != nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("内置窗口暂时不可用，请稍后重试"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
