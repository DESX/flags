// The place to add real map tiles later.
//
// The wireframe is drawn over the globe surface, and that surface is an empty
// stack of Cesium imagery layers. To add a map, append a layer here, e.g.
//
//   scene.imageryLayers.addImageryProvider(
//     new Cesium.UrlTemplateImageryProvider({ url: "/tiles/{z}/{x}/{y}.png" }));
//
// Tiles served from this program just work. For tiles from another host, also
// allow that host in contentSecurityPolicy in internal/app/web.go, and show
// the attribution the provider requires.

export function addBaseLayers(Cesium, scene) {
  // Deliberately empty: the default look is the plain wireframe.
}
