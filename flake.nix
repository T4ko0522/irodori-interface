{
  description = "Irodori API development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      systems = [
        "aarch64-darwin"
        "x86_64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      devShells = forAllSystems (
        system:
        let
          pkgs = import nixpkgs { inherit system; };
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              nodejs_24
              actionlint
              shellcheck
              golangci-lint
              python312
              uv
              libsndfile
              ffmpeg
              pkg-config
              nixfmt
            ];

            UV_PYTHON = "${pkgs.python312}/bin/python3.12";
            UV_PYTHON_DOWNLOADS = "never";
            UV_PYTHON_PREFERENCE = "only-system";
            GOTOOLCHAIN = "local";

            shellHook = ''
              export UV_PROJECT_ENVIRONMENT="$PWD/.venv"
              export UV_CACHE_DIR="$PWD/.uv-cache"
            '';
          };
        }
      );

      formatter = forAllSystems (system: nixpkgs.legacyPackages.${system}.nixfmt);
    };
}
