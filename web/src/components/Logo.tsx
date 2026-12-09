import dark from '../assets/logo-dark.png';
import light from '../assets/logo-light.png';
import { t } from '../i18n';

// The logo follows the theme, as the page's colours do.
export function Logo({ className }: { className: string }) {
  return (
    <picture>
      <source media="(prefers-color-scheme: dark)" srcSet={dark} />
      <img className={className} src={light} alt={t('app.name')} />
    </picture>
  );
}
