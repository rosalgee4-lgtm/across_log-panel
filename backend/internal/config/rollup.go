package config

import "access-log-analytics/internal/model"

// DefaultRollupBackfillDays is how far back the rollup is built unless told otherwise.
const DefaultRollupBackfillDays = 30

// GetRollupConfig returns the pre-aggregation settings.
func GetRollupConfig() model.RollupConfig {
	configMutex.RLock()
	defer configMutex.RUnlock()
	return globalConfig.Rollup
}

// SetRollupConfig stores the pre-aggregation settings.
func SetRollupConfig(next model.RollupConfig) error {
	if next.BackfillDays <= 0 {
		next.BackfillDays = DefaultRollupBackfillDays
	}
	if next.BackfillDays > 366 {
		next.BackfillDays = 366
	}
	configMutex.Lock()
	defer configMutex.Unlock()
	cfg := *globalConfig
	cfg.Rollup = next
	if err := saveConfig(cfg); err != nil {
		return err
	}
	*globalConfig = cfg
	return nil
}
