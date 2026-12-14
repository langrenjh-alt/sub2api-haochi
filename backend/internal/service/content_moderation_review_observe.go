package service

import "crypto/sha256"

// Per-request state only. Do not attach skips to shared model results,
// caches, or content sent to the provider. Reasons are fixed local errors.
type reviewImageSkips struct {
	count int
	first error
}

func (s *reviewImageSkips) add(reason error, count int) {
	if s.first == nil {
		s.first = reason
	}
	s.count += count
}

func (s reviewImageSkips) annotate(meta *ContentModerationEngineMeta) *ContentModerationEngineMeta {
	if s.count == 0 || meta == nil {
		return meta
	}
	copy := *meta
	copy.SkippedImages = s.count
	copy.ImageSkipReason = s.first.Error()
	return &copy
}

type triggeredReviewImages struct {
	clean []string
	skips reviewImageSkips
}

// Both modes use the same bounded, nonblocking validation after a text
// hit. Reject bad media individually, never forward unchecked originals.
func filterTriggeredImages(images []string) triggeredReviewImages {
	var batch triggeredReviewImages
	select {
	case reviewImageSlots <- struct{}{}:
		defer func() { <-reviewImageSlots }()
	default:
		batch.skips.add(errReviewBusy, len(images))
		return batch
	}
	var budget reviewImageBudget
	for i, url := range images {
		if i >= maxReviewImages {
			batch.skips.add(errReviewCount, len(images)-i)
			break
		}
		clean, err := budget.clean(url)
		if err != nil {
			batch.skips.add(err, 1)
			continue
		}
		batch.clean = append(batch.clean, clean)
	}
	return batch
}

// Merge concurrent decodes, not their per-request skip counts. The caller
// hashes only surviving images with the original (unfocused) user text.
func (s *ContentModerationService) prepareTriggeredImages(input *ContentModerationCheckInput, images []string, hash string) []string {
	v, _, _ := s.inflightSync.Do("triggered-images:"+hash, func() (any, error) {
		return filterTriggeredImages(images), nil
	})
	batch, ok := v.(triggeredReviewImages)
	if !ok {
		input.reviewSkips.add(errReviewFormat, len(images))
		return nil
	}
	if batch.skips.count > 0 {
		input.reviewSkips.add(batch.skips.first, batch.skips.count)
	}
	return batch.clean
}

// Local, cache and offline paths still leave an audit trace for unaudited
// images. Never retain text for non-hits solely because a picture failed.
func (s *ContentModerationService) recordSkippedImages(input ContentModerationCheckInput, cfg *ContentModerationConfig) {
	if input.reviewSkips.count == 0 {
		return
	}
	log := s.buildLog(input, cfg, ContentModerationActionAllow, false, "", 0, nil, "", nil, nil, "")
	log.EngineMeta = input.reviewSkips.annotate(&ContentModerationEngineMeta{Engine: cfg.Engine, RulesVersion: openCodeReviewVersion + "-local"})
	s.enqueueRecord(input, cfg, log, "", false, false)
}

func (s *ContentModerationService) cleanReviewText(text, hash string, digest [sha256.Size]byte) bool {
	if s.lookupCleanInputCache(hash, digest) {
		return true
	}
	if suspiciousReviewText(text) {
		return false
	}
	s.storeCleanInputCache(hash, digest)
	return true
}
