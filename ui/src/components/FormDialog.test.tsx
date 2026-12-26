import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import '@/i18n'
import { Field, FormDialog } from './kit'

function renderForm(wide: boolean) {
  render(
    <FormDialog title="New robot account" submitLabel="Create" onSubmit={async () => {}} onClose={() => {}} wide={wide}>
      {Array.from({ length: 12 }, (_, i) => (
        <Field key={i} label={`Field ${i}`} className={i === 11 ? 'sm:col-span-2' : undefined}>
          {ids => <input {...ids} />}
        </Field>
      ))}
    </FormDialog>,
  )
  return { dialog: screen.getByTestId('form-dialog'), body: screen.getByTestId('form-dialog-body') }
}

describe('FormDialog', () => {
  it('scrolls the fields only: the title and the buttons stay in view', () => {
    const { dialog, body } = renderForm(false)
    expect(dialog).toHaveClass('overflow-hidden', 'flex-col')
    expect(body).toHaveClass('overflow-y-auto', 'min-h-0')
    expect(body).toContainElement(screen.getByLabelText('Field 0'))
    expect(body).not.toContainElement(screen.getByText('New robot account'))
    expect(body).not.toContainElement(screen.getByRole('button', { name: 'Create' }))
    expect(dialog).toHaveClass('sm:max-w-md')
  })

  it('wide: a larger dialog with fields side by side', () => {
    const { dialog, body } = renderForm(true)
    expect(dialog).toHaveClass('sm:max-w-2xl')
    expect(dialog).not.toHaveClass('sm:max-w-md')
    expect(body.firstElementChild).toHaveClass('sm:grid-cols-2')
    expect(screen.getByLabelText('Field 11').parentElement).toHaveClass('sm:col-span-2')
  })
})
