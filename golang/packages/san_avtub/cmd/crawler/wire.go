//go:build wireinject

package main

import (
	"context"

	"github.com/google/wire"
	"github.com/wargasipil/san_avtub"
)

// InitializeApp is the wire injector; `wire` (run in this folder) generates wire_gen.go from it.
func InitializeApp(ctx context.Context) (App, func(), error) {
	wire.Build(
		NewCrawlerConfig,
		NewIndex,
		NewRemoteClient,
		NewVidaraClient,
		NewByseClient,
		NewVidHideClient,
		NewDoodClient,
		NewServiceHandler,
		NewProgressHandler,
		san_avtub.NewDefaultEmbedVideoDowloader,
		san_avtub.NewVidaraUploader,
		san_avtub.NewVidaraThumbnailHandler,
		NewMovieMovClient,
		san_avtub.NewMovieMovPostHandler,
		NewXIndex,
		NewXConverter,
		NewXStep,
		NewAppRunHandler,
		NewIndexCompactHandler,
		NewApp,
	)

	return nil, nil, nil
}
