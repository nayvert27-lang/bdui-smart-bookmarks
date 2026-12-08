package store

import (
	"context"
	"time"

	"bdui-core/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Mongo struct {
	client  *mongo.Client
	screens *mongo.Collection
}

func NewMongo(ctx context.Context, uri, dbName string) (*Mongo, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}
	if err := c.Ping(ctx, nil); err != nil {
		return nil, err
	}
	db := c.Database(dbName)
	m := &Mongo{client: c, screens: db.Collection("ui_screens")}
	return m, m.ensureIndexes(ctx, db)
}

func (m *Mongo) ensureIndexes(ctx context.Context, db *mongo.Database) error {
	_, err := m.screens.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "name", Value: 1}, {Key: "variant", Value: 1}, {Key: "version", Value: -1}},
			Options: options.Index().SetUnique(true).SetName("uniq_name_variant_version")},
		{Keys: bson.D{{Key: "name", Value: 1}, {Key: "status", Value: 1}}, Options: options.Index().SetName("name_status")},
	})
	if err != nil {
		return err
	}
	// content_metadata пишет сервис на Python; индекс создаём и здесь, чтобы свежий стек работал быстро.
	_, err = db.Collection("content_metadata").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "url", Value: 1}}, Options: options.Index().SetName("url")},
		{Keys: bson.D{{Key: "created_at", Value: -1}}, Options: options.Index().SetName("created_at")},
	})
	return err
}

func (m *Mongo) Close(ctx context.Context) error { return m.client.Disconnect(ctx) }

func (m *Mongo) PublishedVariants(ctx context.Context, name string) (map[string]*model.Screen, error) {
	cur, err := m.screens.Find(ctx, bson.M{"name": name, "status": "published"},
		options.Find().SetSort(bson.D{{Key: "version", Value: -1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := map[string]*model.Screen{}
	for cur.Next(ctx) {
		var s model.Screen
		if err := cur.Decode(&s); err != nil {
			return nil, err
		}
		if s.Variant == "" {
			s.Variant = "default"
		}
		if _, ok := out[s.Variant]; !ok { // отсортировано по убыванию версии: побеждает первая
			cp := s
			out[s.Variant] = &cp
		}
	}
	return out, cur.Err()
}

func (m *Mongo) InsertIfAbsent(ctx context.Context, s *model.Screen) (bool, error) {
	now := time.Now().UTC()
	s.CreatedAt, s.UpdatedAt = now, now
	res, err := m.screens.UpdateOne(ctx,
		bson.M{"name": s.Name, "variant": s.Variant, "version": s.Version},
		bson.M{"$setOnInsert": s},
		options.Update().SetUpsert(true))
	if err != nil {
		return false, err
	}
	return res.UpsertedCount > 0, nil
}
