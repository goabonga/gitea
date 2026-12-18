import {POST} from '../modules/fetch.ts';
import {reviewManualValidation} from './ActionRunManualValidation.ts';
import type {ActionsJob} from '../modules/gitea-actions.ts';

vi.mock('../modules/fetch.ts', () => ({POST: vi.fn()}));

const locale = {review: 'Review', approvers: 'Approvers', anyWriter: 'Anyone', comment: 'Comment', approve: 'Approve', reject: 'Reject'};

test('reviewManualValidation', async () => {
  vi.mocked(POST).mockResolvedValueOnce(Response.json({ok: true}));
  const job = {
    id: 1,
    name: 'validate',
    link: '/o/r/actions/runs/1/jobs/1',
    manualValidation: {instructions: 'Check <b>it</b>', approvers: ['alice'], decision: 'pending', comment: '', deadline: 0, canDecide: true},
  } as ActionsJob;
  const decided = reviewManualValidation(job, locale);

  const modal = document.querySelector<HTMLDialogElement>('dialog.modal-dialog')!;
  expect(modal.querySelector('.content p')!.textContent).toBe('Check <b>it</b>');
  modal.querySelector('textarea')!.value = 'go';
  modal.querySelector<HTMLButtonElement>('[data-decision="approve"]')!.click();

  expect(await decided).toBe(true);
  expect(vi.mocked(POST).mock.calls[0][0]).toBe('/o/r/actions/runs/1/jobs/1/validate');
  expect((vi.mocked(POST).mock.calls[0][1]!.data as URLSearchParams).toString()).toBe('decision=approve&comment=go');
  expect(document.querySelector('dialog.modal-dialog')).toBeNull();
});
