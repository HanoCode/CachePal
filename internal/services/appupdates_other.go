//go:build !darwin

package services

import "context"

func init() {
	appUpdateSupportFn = func() bool { return false }
	appUpdateCheckFn = func(_ context.Context, _ []string, _ func(AppUpdateDTO) error) error {
		return errAppUpdateUnsupported
	}
	appUpdateUpgradeFn = func(_ context.Context, id string, _ appUpdateAction) AppUpgradeResultDTO {
		return AppUpgradeResultDTO{ID: id, Code: "unsupported"}
	}
}
