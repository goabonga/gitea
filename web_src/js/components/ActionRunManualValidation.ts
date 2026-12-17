import {html, htmlRaw} from '../utils/html.ts';
import {createElementFromHTML} from '../utils/dom.ts';
import {hideModal, showModal} from '../modules/modal.ts';
import {POST} from '../modules/fetch.ts';
import {showErrorToast} from '../modules/toast.ts';
import type {ActionsJob} from '../modules/gitea-actions.ts';

export type ManualValidationReviewLocale = {
  review: string,
  approvers: string,
  anyWriter: string,
  comment: string,
  approve: string,
  reject: string,
};

// reviewManualValidation lets an approver decide a waiting manual validation job in a modal, it resolves to whether they decided.
export function reviewManualValidation(job: ActionsJob, locale: ManualValidationReviewLocale): Promise<boolean> {
  const validation = job.manualValidation!;
  const details = validation.messageHTML ? html`<div class="markup">${htmlRaw(validation.messageHTML)}</div>` : html`
    ${validation.instructions ? htmlRaw`<p class="tw-whitespace-pre-line">${validation.instructions}</p>` : ''}
    <p>${locale.approvers}: ${validation.approvers.length ? validation.approvers.join(', ') : locale.anyWriter}</p>
  `;
  const modal = createElementFromHTML<HTMLDialogElement>(html`
    <dialog class="modal-dialog">
      <div class="header">${locale.review}: ${job.name}</div>
      <div class="content">
        ${htmlRaw(details)}
        <textarea class="tw-w-full tw-mt-2" rows="3" placeholder="${locale.comment}" aria-label="${locale.comment}"></textarea>
      </div>
      <div class="actions">
        <button type="button" class="ui cancel button">${window.config.i18n.modal_cancel}</button>
        <button type="button" class="ui red button" data-decision="reject">${locale.reject}</button>
        <button type="button" class="ui primary button" data-decision="approve">${locale.approve}</button>
      </div>
    </dialog>
  `);
  const comment = modal.querySelector('textarea')!;
  const buttons = modal.querySelectorAll<HTMLButtonElement>('[data-decision]');
  return new Promise((resolve) => {
    let decided = false;
    for (const button of buttons) {
      button.addEventListener('click', async () => {
        for (const b of buttons) b.disabled = true;
        try {
          const data = new URLSearchParams({decision: button.getAttribute('data-decision')!, comment: comment.value});
          const resp = await POST(`${job.link}/validate`, {data});
          if (!resp.ok) {
            const json = await resp.json();
            showErrorToast(json.errorMessage ?? resp.statusText);
            return;
          }
          decided = true;
          hideModal(modal);
        } finally {
          for (const b of buttons) b.disabled = false;
        }
      });
    }
    showModal(modal, {onHidden: () => resolve(decided)});
  });
}
