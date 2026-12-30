// main.go
package main

import (
	"log"
	"net/http"
	"os"
	"verify-golang/util"
)

func init() {
	fetchChainInfo()
	SolcManagerInstance = NewSolcManager()
	staticDir := SolcManagerInstance.cacheDir
	if _, err := os.Stat(staticDir); os.IsNotExist(err) {
		if err := os.Mkdir(staticDir, 0755); err != nil {
			log.Fatal(err)
		}
	}
}

func main() {
	args := os.Args

	var server = func() {
		http.HandleFunc("/verify", verificationHandler)
		http.HandleFunc("POST /storage-layout", storageLayoutHandler)
		util.Logger().Info("Server started on :8081")
		log.Fatal(http.ListenAndServe(":8081", nil))
	}

	if len(args) >= 2 {
		switch args[1] {
		case "download":
			var tagName string
			if len(args) >= 3 {
				tagName = args[2]
			}
			download(tagName)
		default:
			server()
		}
		return
	}
	server()
}
