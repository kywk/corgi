import { cloneElement, useId, useState, type ReactElement, type ReactNode } from 'react';
import { t } from './i18n/form';
import { term } from './format';
import { inline } from './i18n/locale';
import { label } from './labels';

type Described = { 'aria-describedby'?: string };

/** 說明文字以 aria-describedby 關聯，不混進欄位名稱。 */
export function Labelled({
  title,
  required,
  help,
  children,
}: {
  title: string;
  required?: boolean;
  help?: string;
  children: ReactElement<Described>;
}) {
  const id = useId();
  return (
    <div className="field">
      <label className="field">
        <span className="field-title">
          {title}
          {!required && <small>{t('optional')}</small>}
        </span>
        {help ? cloneElement(children, { 'aria-describedby': id }) : children}
      </label>
      {help && (
        <small className="help" id={id}>
          {help}
        </small>
      )}
    </div>
  );
}

export function CheckboxGroup({
  name,
  title,
  options,
  initial,
  required,
  help,
}: {
  name: string;
  title: string;
  options: string[];
  initial: string[];
  required: boolean;
  help?: string;
}) {
  const [checked, setChecked] = useState(() => new Set(initial));
  return (
    <fieldset className="plain">
      <legend>
        {title}
        {!required && <small>{t('optional')}</small>}
      </legend>
      <div className="choices">
        {options.map((option) => (
          <label key={option} className="check">
            <input
              type="checkbox"
              name={name}
              value={option}
              checked={checked.has(option)}
              onChange={(e) => {
                const next = new Set(checked);
                if (e.target.checked) next.add(option);
                else next.delete(option);
                setChecked(next);
              }}
            />
            {term(option)}
          </label>
        ))}
      </div>
      {help && <small className="help">{help}</small>}
      {/* 原本有選、現在全部取消，要明確送出空集合。 */}
      {!required && !checked.size && initial.length > 0 && <input type="hidden" name={`${name}.clear`} value="on" />}
    </fieldset>
  );
}

export function RepeatedGroup<T>({
  name,
  initial,
  required,
  children,
}: {
  name: string;
  initial: T[];
  required: boolean;
  children: (index: number, value: T | undefined) => ReactNode;
}) {
  const [rows, setRows] = useState(() => initial.map((value, i) => ({ value: value as T | undefined, key: String(i) })));
  const title = label(name.split('.').pop()!);
  return (
    <fieldset>
      <legend>{title}</legend>
      {rows.map(({ value, key }, i) => (
        <div key={key} className="repeated">
          <input type="hidden" name={name} value={i} />
          {children(i, value)}
          <button type="button" className="quiet" onClick={() => setRows(rows.filter((row) => row.key !== key))}>
            {t('removeRow', { n: i + 1 })}
          </button>
        </div>
      ))}
      {!required && !rows.length && initial.length > 0 && <input type="hidden" name={`${name}.clear`} value="on" />}
      <button type="button" onClick={() => setRows([...rows, { value: undefined, key: crypto.randomUUID() }])}>
        {t('addRow', { name: inline(title) })}
      </button>
    </fieldset>
  );
}
