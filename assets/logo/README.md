# mars — logo

**Órbita.** Marte y su luna Phobos: los dos extremos de una sesión (local y
remoto) unidos por una sola conexión. La luna "muerde" el planeta dejando un
hueco limpio, así que los dos cuerpos se leen como una sola pieza.

## Archivos

| Archivo | Uso |
|---|---|
| `mars-horizontal.svg` / `-dark.svg` | Logo principal: README, web, cabeceras |
| `mars-stacked.svg` / `-dark.svg` | Espacios cuadrados o verticales |
| `mars-symbol.svg` / `-dark.svg` | Símbolo solo, de 32 px en adelante |
| `mars-symbol-small.svg` / `-dark.svg` | Versión pequeña (luna y hueco más grandes), por debajo de 32 px |
| `mars-wordmark.svg` / `-dark.svg` | Solo el logotipo, cuando el símbolo ya aparece cerca |
| `symbol/` | Un color (negro, blanco, óxido), cuadrado, ícono de app, `favicon.svg` (se adapta al tema claro/oscuro), `favicon.ico`, PNG para web, `site.webmanifest`, `head-snippet.html` |
| `horizontal/`, `stacked/` | Un color (negro, blanco, óxido) en SVG y PNG de 1200 px |
| `presentation/` | Tablero con maquetas (`board.html`, `slides/*.png`) |
| `src/build.py` | Genera toda la geometría maestra (`python3 src/build.py`) |

Uso en el README del repo:

```html
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo/mars-horizontal-dark.svg">
  <img alt="mars" src="assets/logo/mars-horizontal.svg" height="64">
</picture>
```

## Color

| Rol | Fondo claro | Fondo oscuro |
|---|---|---|
| Planeta (óxido) | `#C2410C` · RGB 194 65 12 | `#F0703A` · RGB 240 112 58 |
| Luna y logotipo (tinta) | `#1C1C1C` · RGB 28 28 28 | `#ECECEC` (luna) / `#FFFFFF` (logotipo) |

- CMYK aproximado del óxido: C0 M66 Y94 K24. Para un Pantone, compara con una guía
  impresa (el más cercano es la familia 1675 C / 7599 C); no está verificado.
- Contraste: óxido sobre blanco 5.2:1; óxido oscuro sobre `#1C1C1C` 5.8:1.
- Versiones de un color: negro, blanco u óxido. El hueco entre la luna y el planeta
  es un hueco real, así que siempre funciona en un solo color.

## Espacio y tamaño

- **Espacio libre:** alrededor del logo, como mínimo el diámetro de la luna.
- **Tamaño mínimo:** símbolo de 16 px (con `mars-symbol-small` por debajo de 32 px);
  logo horizontal de 96 px de ancho; apilado de 64 px de ancho.
- **Proporciones fijas:** en el horizontal, la altura de las minúsculas del
  logotipo es la mitad del alto del símbolo; en el apilado, el logotipo va centrado
  bajo el símbolo, separado por 48/190 del alto del símbolo.

## No hacer

- Cambiar la posición, el tamaño o el ángulo (45°) de la luna, o quitar el hueco.
- Poner la luna oscura sobre fondos oscuros: usa las versiones `-dark`.
- Recolorear fuera de la paleta, añadir degradados, sombras o contornos.
- Reescribir "mars" con otra fuente: el logotipo está dibujado a mano (la "s" y la
  "r" con remates planos), no viene de una fuente.
- Estirar, rotar o meter el logo en otra forma que no sea el mosaico del ícono de app.

## Notas

- El logotipo está construido con geometría propia, así que no depende de
  ninguna licencia de fuente.
- No hay búsqueda de marca registrada; si mars se publica como producto, conviene
  hacer una búsqueda en bases de marcas y una búsqueda inversa de imágenes.
