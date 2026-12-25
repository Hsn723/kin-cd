package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

func records(dataDir, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Cybozu-API-Token") != token {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		var req struct {
			App uint64 `json:"app,string"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data, err := os.ReadFile(filepath.Join(dataDir, strconv.FormatUint(req.App, 10)+".json"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}
}

func main() {
	http.HandleFunc("GET /k/v1/records.json", records("/data", os.Getenv("API_TOKEN")))
	log.Fatal(http.ListenAndServeTLS(":8443", "/tls/tls.crt", "/tls/tls.key", nil))
}
