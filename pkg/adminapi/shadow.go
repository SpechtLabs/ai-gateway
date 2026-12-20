package adminapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// minShadow and maxShadow bound a run.
	minShadow = time.Minute

	maxShadow = 24 * time.Hour

	// freshNumbers is how long after a run its numbers are still read from
	// the shared state. They may have last changed when the run began, and
	// are gone KeepNumbers after that.
	freshNumbers = shadow.KeepNumbers - maxShadow
)

// shadowReports lists the runs. The numbers of recent ones come from the
// shared state, and are stored when somebody looks after the run is over.
func (handler *Handler) shadowReports(ctx context.Context, _ call) (reply, humane.Error) {
	reports, reportErr := handler.store.ShadowReports(ctx)
	if reportErr != nil {
		return nil, reportErr
	}

	now := handler.clock()

	for index, report := range reports {
		if handler.numbers == nil || now.Sub(report.Run.EndsAt) > freshNumbers {
			continue
		}

		current, numberErr := handler.numbers.Report(ctx, report.Run)
		if numberErr != nil {
			return nil, numberErr
		}

		// Numbers only grow. Fewer than before means that the shared state
		// lost them.
		if handled(current) <= handled(report) {
			continue
		}

		current.Run = report.Run
		reports[index] = current

		if !now.Before(report.Run.EndsAt) {
			if saveErr := handler.store.SaveShadowReport(ctx, current, nil); saveErr != nil {
				handler.logger.Ctx(ctx).Warn("the numbers of a shadow run were not stored", zap.String("run", report.Run.ID), zap.Error(saveErr))
			}
		}
	}

	for index := range reports {
		reports[index].Differences = append([]v1alpha1.ShadowDifference{}, reports[index].Differences...)
	}

	return v1alpha1.ShadowReportList{Items: reports}, nil
}

// handled counts the requests a report is about.
func handled(report v1alpha1.ShadowReport) int64 {
	return report.Compared + report.Dropped + report.Failed
}

// shadowOrder is the body of a new run.
type shadowOrder struct {
	Tag             string  `json:"tag"`
	Mode            string  `json:"mode"`
	SamplePercent   float64 `json:"samplePercent"`
	DurationSeconds int64   `json:"durationSeconds"`

	// Policies is a zip file, only for the tag shadow.TagPolicies.
	Policies []byte `json:"policies"`
}

func (handler *Handler) startShadow(ctx context.Context, request call) (reply, humane.Error) {
	var order shadowOrder

	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	if orderErr := handler.checkShadow(order); orderErr != nil {
		return nil, orderErr
	}

	version, policyErr := checkPolicies(order)
	if policyErr != nil {
		return nil, policyErr
	}

	now := handler.clock().UTC()

	reports, reportErr := handler.store.ShadowReports(ctx)
	if reportErr != nil {
		return nil, reportErr
	}

	// Replicas follow one run at a time.
	if slices.ContainsFunc(reports, func(report v1alpha1.ShadowReport) bool { return now.Before(report.Run.EndsAt) }) {
		return nil, refusal(http.StatusConflict, humane.New("A shadow run is still going.", "Stop it first, or wait until it ends."))
	}

	run := v1alpha1.ShadowRun{
		ID: id.New(), Tag: order.Tag, Mode: shadow.ModeReplay, SamplePercent: order.SamplePercent,
		StartedBy: request.principal.ID, StartedAt: now, EndsAt: now.Add(time.Duration(order.DurationSeconds) * time.Second),
	}
	entry := handler.entry(request, "shadow.start", run.Tag, map[string]string{
		"run": run.ID, "mode": run.Mode, "samplePercent": strconv.FormatFloat(run.SamplePercent, 'f', -1, 64), "endsAt": run.EndsAt.Format(time.RFC3339),
	})

	if version != "" {
		entry.Details["policies"] = version
	}

	if recordErr := handler.store.SaveShadowReport(ctx, v1alpha1.ShadowReport{Run: run}, &entry); recordErr != nil {
		return nil, recordErr
	}

	if publishErr := handler.publishStart(ctx, run, order.Policies); publishErr != nil {
		// Without this, the failed run would keep others from starting.
		run.EndsAt = now

		if undoErr := handler.store.SaveShadowReport(ctx, v1alpha1.ShadowReport{Run: run}, nil); undoErr != nil {
			handler.logger.Ctx(ctx).Error("a shadow run that didn't start is listed as running", zap.String("run", run.ID), zap.Error(undoErr))
		}

		return nil, humane.Wrap(publishErr, "The shadow run could not be started.", "Try again in a few seconds.")
	}

	return run, nil
}

func (handler *Handler) checkShadow(order shadowOrder) humane.Error {
	if order.Tag != shadow.TagPolicies && !slices.Contains(handler.candidates, order.Tag) {
		return badRequest(fmt.Sprintf("There is no candidate with the tag %q.", order.Tag), "Use a tag from `shadow.candidates` in the configuration, or `policies` with a package of policies.")
	}

	if order.Mode != "" && order.Mode != shadow.ModeReplay {
		return badRequest("The mode isn't valid.", "Use `replay`, or leave it out.")
	}

	if !(order.SamplePercent > 0 && order.SamplePercent <= 100) {
		return badRequest("The sample isn't valid.", "Use more than 0 and at most 100 percent.")
	}

	if order.DurationSeconds < int64(minShadow.Seconds()) || order.DurationSeconds > int64(maxShadow.Seconds()) {
		return badRequest("The duration isn't valid.", "Use at least a minute and at most a day.")
	}

	return nil
}

// checkPolicies returns the version of the policies in an order. They have to
// compile here, because a replica that can't load them compares nothing.
func checkPolicies(order shadowOrder) (string, humane.Error) {
	if order.Tag != shadow.TagPolicies {
		if len(order.Policies) > 0 {
			return "", badRequest("Policies can't be tried with this tag.", "Use the tag `policies`, or leave out `policies`.")
		}

		return "", nil
	}

	if len(order.Policies) == 0 {
		return "", badRequest("The policies to try are missing.", "Send a zip file with them in `policies`, encoded as base64.")
	}

	set, unpackErr := policy.Unpack(order.Policies)
	if unpackErr != nil {
		return "", refusal(http.StatusBadRequest, unpackErr)
	}

	return set.Version(), nil
}

// publishStart tells all replicas. The policies go first, so that no replica
// begins with those of an earlier run.
func (handler *Handler) publishStart(ctx context.Context, run v1alpha1.ShadowRun, policies []byte) humane.Error {
	if run.Tag == shadow.TagPolicies {
		// The version is the run's, and not that of the content. Replicas
		// drop the policies after a run, and would not load a version again.
		document := state.Document{Name: state.DocumentCandidatePolicies, Version: run.ID, Content: policies}
		if publishErr := handler.state.Publish(ctx, document); publishErr != nil {
			return publishErr
		}
	}

	return handler.publishRun(ctx, run.ID, &run)
}

// publishRun publishes the run that is on. Nil ends it.
func (handler *Handler) publishRun(ctx context.Context, version string, run *v1alpha1.ShadowRun) humane.Error {
	content, encodeErr := shadow.Encode(run)
	if encodeErr != nil {
		return encodeErr
	}

	return handler.state.Publish(ctx, state.Document{Name: state.DocumentShadow, Version: version, Content: content})
}

// stopShadow tells the replicas first: copies that still go out are worse
// than a wrong end in the list.
func (handler *Handler) stopShadow(ctx context.Context, request call) (reply, humane.Error) {
	reports, reportErr := handler.store.ShadowReports(ctx)
	if reportErr != nil {
		return nil, reportErr
	}

	position := slices.IndexFunc(reports, func(report v1alpha1.ShadowReport) bool { return report.Run.ID == request.PathValue("id") })
	if position < 0 {
		return nil, refusal(http.StatusNotFound, humane.New("There is no such shadow run.", "Reload the list."))
	}

	report, now := reports[position], handler.clock().UTC()
	if !now.Before(report.Run.EndsAt) {
		return nil, refusal(http.StatusConflict, humane.New("The shadow run has ended already.", "Reload the list."))
	}

	report.Run.EndsAt = now

	if publishErr := handler.publishRun(ctx, report.Run.ID+"-ended", nil); publishErr != nil {
		return nil, humane.Wrap(publishErr, "The shadow run could not be stopped.", "Try again in a few seconds.")
	}

	entry := handler.entry(request, "shadow.stop", report.Run.Tag, map[string]string{"run": report.Run.ID})
	if recordErr := handler.store.SaveShadowReport(ctx, report, &entry); recordErr != nil {
		return nil, humane.Wrap(recordErr, "The shadow run has stopped, but this could not be recorded.", "The list shows its planned end.")
	}

	return nil, nil
}
