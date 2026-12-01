# Contributing Translations to Nexara

Thank you for helping translate Nexara! This guide explains how to add a new language or improve existing translations.

> **Status: the i18n rollout is partial.** Every namespace file below has at least one consumer in the UI, but many components still carry hardcoded English strings. `audit`, `inventory` and `events` have only one or two consumers, so translating them changes little on screen, while `common`, `backup`, `vms`, `networks`, `clusters`, `power` and `access` are used widely. Check a namespace's reach before you spend time on it: `grep -rnE 'useTranslation\(.*"<namespace>"|ns: "<namespace>"|"<namespace>:' frontend/src`. Converting hardcoded strings to `t()` as you go is a welcome contribution in its own right — just keep it in a separate commit from the translation itself.

## Directory Structure

```
frontend/src/locales/
├── CONTRIBUTING.md          ← You are here
├── en/                      ← English (base language)
│   ├── common.json          ← Shared UI strings (buttons, labels, status)
│   ├── navigation.json      ← Sidebar navigation labels
│   ├── auth.json            ← Login, register, 2FA
│   ├── dashboard.json       ← Dashboard page and widgets
│   ├── settings.json        ← Appearance and security settings
│   ├── admin.json           ← User, role, LDAP, OIDC, branding admin
│   ├── clusters.json        ← Cluster management
│   ├── inventory.json       ← Inventory page
│   ├── vms.json             ← VM/CT management
│   ├── storage.json         ← Storage management
│   ├── backup.json          ← Backup management
│   ├── alerts.json          ← Alert engine
│   ├── security.json        ← CVE scanning, rolling updates
│   ├── topology.json        ← Topology visualization
│   ├── console.json         ← Console page
│   ├── reports.json         ← Reports page
│   ├── audit.json           ← Audit log
│   ├── ceph.json            ← Ceph storage
│   ├── networks.json        ← Network management
│   ├── snapshots.json       ← Central guest snapshots page
│   ├── access.json          ← Access control (Proxmox users, tokens, ACLs)
│   ├── docs.json            ← The Docs page
│   ├── power.json           ← Power page and UPS cards
│   ├── events.json          ← Activity labels for syslog settings actions
│   ├── mappings.json        ← USB and PCI resource mappings
│   ├── ha.json              ← High availability
│   ├── guest-tools.json     ← Guest tools policy and the virtio-win ISO
│   ├── history.json         ← The History timeline every object shares
│   └── history-<kind>.json  ← One kind of object's History (history-guest: a VM's or container's)
```

## Adding a New Language

### Step 1: Copy the English translations

```bash
cp -r frontend/src/locales/en frontend/src/locales/<lang-code>
```

Use standard BCP 47 language codes: `de`, `fr`, `es`, `ja`, `zh`, `pt-BR`, etc.

### Step 2: Translate the JSON files

Edit each JSON file in your new language directory. Translate the **values** only — never change the keys.

```json
// en/common.json
{
  "save": "Save",
  "cancel": "Cancel"
}

// de/common.json
{
  "save": "Speichern",
  "cancel": "Abbrechen"
}
```

### Step 3: Handle interpolation variables

Some strings contain `{{variable}}` placeholders. Keep these exactly as-is in your translations:

```json
// en/auth.json
{
  "signInWith": "Sign in with {{provider}}"
}

// de/auth.json
{
  "signInWith": "Anmelden mit {{provider}}"
}
```

### Step 4: Register the new language

1. **Import translations** in `frontend/src/lib/i18n.ts`:

```typescript
// Add imports for the new language
import commonDE from "@/locales/de/common.json";
import navigationDE from "@/locales/de/navigation.json";
// ... import all namespace files

// Add to resources object
export const resources = {
  en: { /* ... existing */ },
  de: {
    common: commonDE,
    navigation: navigationDE,
    // ... all namespaces
  },
} as const;
```

2. **Add to supported languages** in `frontend/src/lib/i18n.ts`:

```typescript
export const supportedLanguages = [
  { code: "en", name: "English", nativeName: "English" },
  { code: "de", name: "German", nativeName: "Deutsch" },
] as const;
```

That's it! The language will automatically appear in the language selector at Settings > Appearance.

Two details to check when you register a language:

- The cluster pages' History namespaces (`history-ha`, `history-pools`, `history-firewall` and so on) are not listed one by one in `i18n.ts`. `frontend/src/locales/history-cluster-objects.ts` imports them from `./en/` and exports them as `historyClusterObjectsEN`, which `i18n.ts` spreads into `resources.en`. A new language needs the same kind of file (or the same imports) for its own directory, spread into its `resources` entry. The other `history-*` namespaces (`history-guest`, `history-node`, `history-storage` and so on) are imported directly in `i18n.ts`.
- Any key or namespace missing from your language falls back to English (`fallbackLng: "en"`), and `common` is the default namespace (`defaultNS`). The chosen language is saved as the user's `language` preference and in the browser's `nexara-language` entry.

## Translation Guidelines

### Do
- Keep translations concise — UI space is limited
- Preserve all `{{variable}}` placeholders exactly as they appear
- Test your translations in the UI to check for text overflow
- Translate all files in the language directory — partial translations are confusing

### Don't
- Don't change JSON keys — only translate values
- Don't translate technical terms like "VMID", "CIDR", "OSD", "CRUSH"
- Don't translate brand names: "Nexara", "Proxmox", "Ceph", "Proxmox Backup Server"
- Don't add or remove keys — keep the same structure as English

### Pluralization

i18next supports pluralization with `_one` / `_other` suffixes:

```json
{
  "recoveryCodesRemaining_one": "{{count}} recovery code remaining",
  "recoveryCodesRemaining_other": "{{count}} recovery codes remaining"
}
```

Some languages need additional plural forms. See [i18next pluralization docs](https://www.i18next.com/translation-function/plurals) for your language's rules.

## Testing Your Translations

1. Start the dev server: `cd frontend && npm run dev`
2. Go to Settings > Appearance > Language
3. Select your language
4. Navigate through the app to verify all strings are translated
5. Check for text overflow, especially in buttons and table headers

Before you open the pull request, run the i18n tests: `cd frontend && npx vitest run src/lib/i18n.test.ts src/features/history/lib/history.test.ts`. The first checks that the expected namespaces are registered, that English is in `supportedLanguages` and that every namespace has keys. The second checks that every `history*.json` file under `en/` is registered in `i18n.ts`. Both read `resources.en`, so they do not compare your language's keys with English. Do that yourself.

## Submitting

1. Fork the repository, then create a branch on your fork: `git checkout -b feat/i18n-<lang-code>`
2. Commit your translations: `git commit -m "feat: add <language> translations"`
3. Open a pull request on GitHub with a summary of what was translated. GitHub is the upstream repository, so a maintainer merges your PR in place onto `master` like any other project.
