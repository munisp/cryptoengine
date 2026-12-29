package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": "simulator"})
	})
	mux.HandleFunc("POST /quotes", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			QuoteID       string `json:"quoteId"`
			TransactionID string `json:"transactionId"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.QuoteID == "" || input.TransactionID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "quoteId and transactionId are required"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"quoteId": input.QuoteID, "transactionId": input.TransactionID,
			"ilpPacket": "simulator." + digest(input.TransactionID), "condition": digest(input.QuoteID),
			"expiration": time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339),
		})
	})
	mux.HandleFunc("POST /transfers", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			TransferID string `json:"transferId"`
			IlpPacket  string `json:"ilpPacket"`
			Condition  string `json:"condition"`
			Expiration string `json:"expiration"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.TransferID == "" || input.IlpPacket == "" || input.Condition == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "transferId, ilpPacket and condition are required"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"transferId": input.TransferID, "transferState": "RESERVED", "providerMode": "simulator"})
	})
	port := os.Getenv("PORT")
	if port == "" {
		port = "4200"
	}
	log.Printf("Mojaloop simulator listening on :%s; no real funds move", port)
	log.Fatal(http.ListenAndServe(":"+port, mux))
}
