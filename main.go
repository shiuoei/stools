package main

import (
	"log"
	"os"

	"github.com/shiuoei/stools/internal/app"
	"github.com/shiuoei/stools/internal/cutoutproc"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/ocr"
)

func main() {
	ocr.HandleWorker()
	cutoutproc.HandleWorker()
	if len(os.Args) == 2 && os.Args[1] == fileops.RecycleHelperFlag {
		if err := app.RunRecycleHelper(); err != nil {
			os.Exit(1)
		}
		return
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
