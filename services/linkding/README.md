# linkding

Bookmarks for every browser and device: https://tekindar.tail14cac9.ts.net:10001 ([docs](https://linkding.link)).
Data is SQLite in the `linkding-data` volume, included in `scripts/backup.sh`.

```bash
docker compose up -d
docker compose exec linkding python manage.py createsuperuser --username=Tekindar   # first time only, asks for a password
```

- Browser: install the [linkding extension](https://addons.mozilla.org/firefox/addon/linkding-extension/), then enter the URL above and the API token from linkding's Settings > Integrations. `Alt+Shift+L` saves the current page, `ld` in the address bar searches.
- Existing bookmarks: export them from the browser as HTML, then import the file in Settings > General.
- Forgot the password: `docker compose exec linkding python manage.py changepassword Tekindar`
