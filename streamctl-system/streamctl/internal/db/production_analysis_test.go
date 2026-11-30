package db

import "testing"

func TestEmptyAdSegmentsRoundTripAndRejectInvalidReplacement(t *testing.T) {
	d := productionTestDB(t)
	source := "atx22/recordings/talk.mp4"
	cuts := []ProductionCut{{Source: source, InMS: 100, OutMS: 500}, {IsAd: true}, {Source: source, InMS: 500, OutMS: 1000}}
	if err := d.ReplaceProductionCuts("atx22", "talk", cuts); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []ProductionCut{{}, {IsAd: true, InMS: 1}, {IsAd: true, Source: "other/recordings/ad.mp4", OutMS: 20}} {
		if err := d.ReplaceProductionCuts("atx22", "talk", []ProductionCut{bad}); err == nil {
			t.Fatalf("accepted invalid segment %+v", bad)
		}
	}
	got, err := d.ListProductionCuts("atx22")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["talk"]) != 3 || !got["talk"][1].IsAd || got["talk"][1].Source != "" || got["talk"][2].InMS != 500 {
		t.Fatalf("ad slot changed: %+v", got)
	}
}

func TestExistingCutTableMigratesWithoutLosingSourceWindows(t *testing.T) {
	d := productionTestDB(t)
	_, err := d.Exec(`DROP TABLE production_cuts;
 CREATE TABLE production_cuts(conference TEXT NOT NULL,talk_id TEXT NOT NULL,position INTEGER NOT NULL,
 source_object_key TEXT NOT NULL,source_type TEXT NOT NULL DEFAULT 'video',in_ms INTEGER NOT NULL,
 out_ms INTEGER NOT NULL CHECK(out_ms>in_ms),updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(conference,talk_id,position));
 INSERT INTO production_cuts(conference,talk_id,position,source_object_key,in_ms,out_ms)
 VALUES('atx22','talk',0,'atx22/recordings/talk.mp4',1234,9876);`)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Migrate(); err != nil {
		t.Fatal(err)
	}
	got, err := d.ListProductionCuts("atx22")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["talk"]) != 1 || got["talk"][0].InMS != 1234 || got["talk"][0].OutMS != 9876 {
		t.Fatalf("migration changed cut: %+v", got)
	}
	if err = d.ReplaceProductionCuts("atx22", "talk", []ProductionCut{{IsAd: true}}); err != nil {
		t.Fatalf("empty slot after migration: %v", err)
	}
	if err = d.Migrate(); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
}

func TestAdCuesRoundTripAndInvalidReplacementIsAtomic(t *testing.T) {
	d := productionTestDB(t)
	cut := ProductionCut{Source: "atx22/recordings/talk.mp4", InMS: 100, OutMS: 1000, AdBreaks: []int64{800, 300}}
	if err := d.ReplaceProductionCuts("atx22", "talk", []ProductionCut{cut}); err != nil {
		t.Fatal(err)
	}
	for _, ads := range [][]int64{{100}, {1000}, {300, 300}, {-1}} {
		bad := cut
		bad.AdBreaks = ads
		if err := d.ReplaceProductionCuts("atx22", "talk", []ProductionCut{bad}); err == nil {
			t.Fatalf("accepted invalid ad cues %v", ads)
		}
	}
	saved, err := d.ListProductionCuts("atx22")
	if err != nil {
		t.Fatal(err)
	}
	segments := saved["talk"]
	if len(segments) != 5 || !segments[1].IsAd || !segments[3].IsAd || segments[0].OutMS != 300 || segments[2].InMS != 300 || segments[2].OutMS != 800 || segments[4].InMS != 800 {
		t.Fatalf("legacy cues did not expand safely: %+v", segments)
	}
	if err := d.Migrate(); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
}

func TestAnalysisQueueRetainsModeAcrossClaimsAndDoesNotChangeRunningWork(t *testing.T) {
	d := productionTestDB(t)
	source, proxy := "atx22/recordings/talk.mp4", "atx22/recordings/workspace/talk.proxy.mp4"
	job, _, err := d.EnqueueProductionAnalysisJob(source, proxy)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := d.ClaimProductionProxyGPUJob("worker")
	if err != nil || !claimed.AnalysisOnly {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	_, queued, err := d.EnqueueProductionProxyJob(source, proxy)
	if err != nil || queued {
		t.Fatalf("changed running job: %v %v", queued, err)
	}
	running, err := d.ProductionProxyJobBySource(source)
	if err != nil || !running.AnalysisOnly {
		t.Fatalf("lost analysis mode: %+v %v", running, err)
	}
	if err := d.FinishProductionProxyJob(job.ID, 1000); err != nil {
		t.Fatal(err)
	}
	next, queued, err := d.EnqueueProductionProxyJob(source, proxy)
	if err != nil || !queued || next.AnalysisOnly {
		t.Fatalf("preview requeue mode: %+v %v", next, err)
	}
}
