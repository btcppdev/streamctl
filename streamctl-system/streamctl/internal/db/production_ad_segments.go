package db

// SQLite requires rebuilding the table to allow zero-length, source-free ad
// slots while retaining the positive-duration constraint for actual media.
func (db *DB) migrateProductionAdSegments() error {
	if exists, err := db.hasColumn("production_cuts", "ad_breaks_json"); err != nil {
		return err
	} else if !exists {
		if _, err := db.Exec(`ALTER TABLE production_cuts ADD COLUMN ad_breaks_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	exists, err := db.hasColumn("production_cuts", "is_ad")
	if err != nil || exists {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE production_cuts_next (
 conference TEXT NOT NULL, talk_id TEXT NOT NULL, position INTEGER NOT NULL CHECK(position >= 0),
 source_object_key TEXT NOT NULL, source_type TEXT NOT NULL DEFAULT 'video' CHECK(source_type IN ('video','chunkedVideo')),
 in_ms INTEGER NOT NULL CHECK(in_ms >= 0), out_ms INTEGER NOT NULL,
 is_ad INTEGER NOT NULL DEFAULT 0 CHECK(is_ad IN (0,1)),
 updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, ad_breaks_json TEXT NOT NULL DEFAULT '[]',
 PRIMARY KEY(conference,talk_id,position),
 CHECK((is_ad = 1 AND source_object_key = '' AND in_ms = 0 AND out_ms = 0) OR (source_object_key <> '' AND out_ms > in_ms))
 );
 INSERT INTO production_cuts_next(conference,talk_id,position,source_object_key,source_type,in_ms,out_ms,updated_at,ad_breaks_json)
 SELECT conference,talk_id,position,source_object_key,source_type,in_ms,out_ms,updated_at,ad_breaks_json FROM production_cuts;
 DROP TABLE production_cuts;
 ALTER TABLE production_cuts_next RENAME TO production_cuts;
 CREATE INDEX production_cuts_conference_idx ON production_cuts(conference,talk_id,position);`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
