// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package mailer

import (
	"bytes"
	"context"
	"fmt"

	actions_model "gitea.dev/models/actions"
	access_model "gitea.dev/models/perm/access"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unit"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/log"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/templates"
	"gitea.dev/modules/translation"
	sender_service "gitea.dev/services/mailer/sender"
)

const tplManualValidation templates.TplName = "mail/repo/actions/manual_validation"

// MailManualValidationRequest asks the approvers of a manual validation job to decide,
// or the user who triggered the run when the validation names no approver.
func MailManualValidationRequest(ctx context.Context, repo *repo_model.Repository, job *actions_model.ActionRunJob) error {
	if setting.MailService == nil {
		return nil
	}
	v, err := actions_model.GetRunJobValidation(ctx, job.RepoID, job.ID)
	if err != nil {
		return err
	}
	if err := job.LoadAttributes(ctx); err != nil {
		return err
	}
	recipients := []*user_model.User{job.Run.TriggerUser}
	if len(v.Approvers) > 0 {
		if recipients, err = v.LoadApproverUsers(ctx); err != nil {
			return err
		}
	}

	link := fmt.Sprintf("%s/actions/runs/%d/jobs/%d", repo.HTMLURL(ctx), job.RunID, job.ID)
	for _, recipient := range recipients {
		if !recipient.IsMailable() {
			continue
		}
		pref, err := user_model.GetUserSetting(ctx, recipient.ID,
			user_model.SettingsKeyEmailNotificationGiteaActions, user_model.SettingEmailNotificationGiteaActionsFailureOnly)
		if err != nil {
			return err
		}
		if pref == user_model.SettingEmailNotificationGiteaActionsDisabled {
			continue
		}
		perm, err := access_model.GetIndividualUserRepoPermission(ctx, repo, recipient)
		if err != nil {
			return err
		}
		if !perm.CanWrite(unit.TypeActions) && !recipient.IsAdmin { // such an approver cannot decide
			continue
		}

		locale := translation.NewLocale(recipient.Language)
		subject := locale.TrString("mail.repo.actions.manual_validation.subject", repo.FullName(), job.Name)
		var body bytes.Buffer
		if err := LoadedTemplates().BodyTemplates.ExecuteTemplate(&body, string(tplManualValidation), map[string]any{
			"Subject":      subject,
			"Link":         link,
			"JobName":      job.Name,
			"RunTitle":     job.Run.Title,
			"Instructions": v.Instructions,
			"locale":       locale,
		}); err != nil {
			return err
		}
		log.Trace("Sending manual validation email to %s (UID: %d)", recipient.Name, recipient.ID)
		msg := sender_service.NewMessageFrom(recipient.EmailTo(), fromDisplayName(job.Run.TriggerUser), setting.MailService.FromEmail, subject, body.String())
		msg.Info = fmt.Sprintf("UID: %d, manual validation of job %d", recipient.ID, job.ID)
		for key, value := range generateMetadataHeaders(repo) {
			msg.SetHeader(key, value)
		}
		SendAsync(msg)
	}
	return nil
}
