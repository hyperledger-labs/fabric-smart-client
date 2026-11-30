# Vendored stylesheet

`beer.min.css` is [Beer CSS](https://www.beercss.com) 5.0.3, MIT licensed
([`LICENSE-beercss`](LICENSE-beercss)), copied unchanged from the npm package
`beercss@5.0.3` (`package/dist/cdn/beer.min.css`). Its SHA-256 is
`9415a6ee147efc95a8713e2c1a3c8c387c7f78c6b34ada6dc309ef0d18f34de7`.

Only the stylesheet is vendored. Its icon fonts and shape images are not, and
the stylesheet loads the fonts from a CDN, so the example's pages use no icon
or shape classes.

To update it, replace both files from the new package and check the pages:

```bash
npm pack beercss@<version>
tar xzf beercss-<version>.tgz package/dist/cdn/beer.min.css package/LICENSE
cp package/dist/cdn/beer.min.css beer.min.css
cp package/LICENSE LICENSE-beercss
```
