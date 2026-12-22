import { cn } from '@/lib/utils';

type Props = React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'primary' | 'secondary'; size?: 'sm' | 'md' };

export function Button({ variant = 'primary', size = 'md', className, ...rest }: Props) {
  return (
    <button
      type="button"
      {...rest}
      className={cn(
        'inline-flex min-h-11 items-center justify-center gap-2 rounded-lg font-semibold transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        size === 'sm' ? 'px-3.5 py-2 text-sm' : 'px-4 py-2.5',
        variant === 'primary'
          ? 'bg-orange-500 text-stone-900 hover:bg-orange-400'
          : 'border border-stone-700 bg-transparent font-normal text-stone-100 hover:border-orange-400',
        className,
      )}
    />
  );
}
