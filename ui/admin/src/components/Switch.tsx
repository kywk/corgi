/** DogStack 切換鈕：同一份內容換呈現方式，或從少數選項擇一並立即套用。 */
export function Switch<T extends string>({
  label,
  labelledBy,
  options,
  value,
  onChange,
}: {
  label?: string;
  labelledBy?: string;
  options: { id: T; title: string }[];
  value: T;
  onChange: (id: T) => void;
}) {
  return (
    <div className="ds-switch" role="group" aria-label={label} aria-labelledby={labelledBy}>
      {options.map(({ id, title }) => (
        <button key={id} type="button" className="ds-option" aria-pressed={id === value} onClick={() => onChange(id)}>
          {title}
        </button>
      ))}
    </div>
  );
}
