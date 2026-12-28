package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvector "github.com/pgvector/pgvector-go"
	pgxvector "github.com/pgvector/pgvector-go/pgx"
	"github.com/urfave/cli/v2"
)

//go:embed image_features.sql
var imageSchema string

func imageColorRows(id int64, palette json.RawMessage) ([][]any, error) {
	var colors []dominantColor
	if err := json.Unmarshal(palette, &colors); err != nil {
		return nil, err
	}
	rows := make([][]any, 0, len(colors))
	for rank, c := range colors {
		lab, err := hexToLab(c.Hex)
		if err != nil {
			return nil, err
		}
		rows = append(rows, []any{id, int16(rank), pgvector.NewVector(lab[:]), float32(c.Fraction)})
	}
	return rows, nil
}

var imageColorColumns = []string{"image_id", "rank", "lab", "fraction"}

// Persist each distinct file even if PDQ has matched a previous group.
func writeImage(ctx context.Context, tx pgx.Tx, cid string, image *ImageEmbedding) error {
	var id int64
	err := tx.QueryRow(ctx, `
  INSERT INTO image_features(blob_cid,embedding,junk_score,source) VALUES($1,$2,$3,'inferred')
  ON CONFLICT(blob_cid) DO UPDATE SET embedding=excluded.embedding,junk_score=excluded.junk_score,source='inferred'
  WHERE image_features.source<>'inferred' RETURNING id`, cid, pgvector.NewVector(image.Embedding), image.JunkScore).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	colors, err := imageColorRows(id, image.DominantColors)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM image_color WHERE image_id=$1", id); err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"image_color"}, imageColorColumns, pgx.CopyFromRows(colors))
	return err
}

func imageMigrationEnabled(c *cli.Context) bool {
	host := c.String("service-hostname")
	return host == "dev.currents.is" || (host == "api.currents.is" && c.Bool("image-write"))
}

func imageMigrationPool(ctx context.Context, c *cli.Context) (*pgxpool.Pool, error) {
	if !imageMigrationEnabled(c) {
		return nil, errors.New("image migration requires staging or explicit IMAGE_WRITE on production")
	}
	cfg, err := pgxpool.ParseConfig(c.String("database-url"))
	if err != nil {
		return nil, err
	}
	cfg.AfterConnect = pgxvector.RegisterTypes
	return pgxpool.NewWithConfig(ctx, cfg)
}

// Stream the historical save palettes through the same hex conversion as ingestion.
// A restart skips complete palettes. Live writers own inferred files.
func seedImagePalettes(c *cli.Context) error {
	ctx := c.Context
	pool, err := imageMigrationPool(ctx, c)
	if err != nil {
		return err
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `
  SELECT f.id,p.dominant_colors FROM image_features f
  JOIN (SELECT DISTINCT ON(pds_blob_cid) pds_blob_cid,dominant_colors FROM save
   WHERE content_nsid='is.currents.content.image' AND jsonb_array_length(dominant_colors)>0
   ORDER BY pds_blob_cid,uri) p ON p.pds_blob_cid=f.blob_cid
  WHERE f.source<>'inferred' AND NOT EXISTS (SELECT FROM image_color c WHERE c.image_id=f.id)
  ORDER BY f.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch [][]any
	var total int64
	flush := func() error {
		n, err := pool.CopyFrom(ctx, pgx.Identifier{"image_color"}, imageColorColumns, pgx.CopyFromRows(batch))
		total += n
		batch = batch[:0]
		return err
	}
	for rows.Next() {
		var id int64
		var palette json.RawMessage
		if err := rows.Scan(&id, &palette); err != nil {
			return err
		}
		colors, err := imageColorRows(id, palette)
		if err != nil {
			return err
		}
		batch = append(batch, colors...)
		if len(batch) >= 25000 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	slog.Info("indexed image colors", "colors", total)
	return nil
}
