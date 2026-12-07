import type { DeliveryClientId } from '../deliveryClients';

/**
 * Self-contained crisp vector icons for each supported client entry.
 * Rendered inline so desktop builds work completely offline with consistent sizing.
 */
export function ClientAppIcon({
  client,
  size = 20,
}: {
  client: DeliveryClientId;
  size?: number;
}) {
  switch (client) {
    case 'mihomo':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className="rl-client-icon"
        >
          <rect width="24" height="24" rx="6" fill="#2563EB" />
          <path
            d="M6.5 16.5V9.2L9.4 11.4C10.2 10.9 11.1 10.7 12 10.7C12.9 10.7 13.8 10.9 14.6 11.4L17.5 9.2V16.5C17.5 17.6 16.6 18.5 15.5 18.5H8.5C7.4 18.5 6.5 17.6 6.5 16.5Z"
            fill="#FFFFFF"
          />
          <circle cx="10" cy="14.6" r="1.05" fill="#2563EB" />
          <circle cx="14" cy="14.6" r="1.05" fill="#2563EB" />
          <path d="M11.1 16.4H12.9L12 17.3L11.1 16.4Z" fill="#2563EB" />
        </svg>
      );
    case 'singbox':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className="rl-client-icon"
        >
          <rect width="24" height="24" rx="6" fill="#0F766E" />
          <path
            d="M12 5.4L17.8 8.7V15.3L12 18.6L6.2 15.3V8.7L12 5.4Z"
            stroke="#FFFFFF"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <path
            d="M12 12L17.8 8.7M12 12L6.2 8.7M12 12V18.6"
            stroke="#FFFFFF"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );
    case 'hiddify':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className="rl-client-icon"
        >
          <rect width="24" height="24" rx="6" fill="#1D4ED8" />
          <rect x="6" y="13.5" width="3" height="5" rx="1.2" fill="#93C5FD" />
          <rect x="10.5" y="10" width="3" height="8.5" rx="1.2" fill="#DBEAFE" />
          <rect x="15" y="6" width="3" height="12.5" rx="1.2" fill="#FFFFFF" />
        </svg>
      );
    case 'shadowrocket':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className="rl-client-icon"
        >
          <rect width="24" height="24" rx="6" fill="#4F46E5" />
          <path
            d="M16.8 7.2C14.1 7.2 11.4 8.5 9.6 10.7L7.2 11.1L5.8 12.9L8.3 13.7L10.3 15.7L11.1 18.2L12.9 16.8L13.3 14.4C15.5 12.6 16.8 9.9 16.8 7.2Z"
            fill="#FFFFFF"
          />
          <circle cx="13.2" cy="10.8" r="1.25" fill="#4F46E5" />
          <path
            d="M7.2 16.8C6.6 17.4 6.2 18.1 6.1 18.6C6.6 18.5 7.3 18.1 7.9 17.5L8.9 16.5L7.9 15.5L7.2 16.8Z"
            fill="#C7D2FE"
          />
        </svg>
      );
  }
}
