package main

import (
	"github.com/gin-gonic/gin"
	"github.com/hugoschool/area/backend/routes"
)

func main() {
	router := gin.Default()

	router.GET("/ping", routes.PingHandler)

	// Uses PORT env by default
	// See deployment docs
	err := router.Run()
	if err != nil {
		panic(err)
	}
}
