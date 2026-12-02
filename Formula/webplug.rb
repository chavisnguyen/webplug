class Webplug < Formula
  desc "Turn logged-in websites into a local MCP Tool Router"
  homepage "https://github.com/chavisnguyen/webplug"
  license "MIT"

  # NOTE: `url`/`sha256` below are rewritten on every published Release by
  # the "Release assets" workflow (.github/workflows/release.yml). Do not edit
  # by hand. (`version` is inferred from the tag in the URL.)
  livecheck do
    url :homepage
    strategy :github_latest
  end

  on_macos do
    on_arm do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.1/webplug-darwin-arm64.tar.gz"
      sha256 "41a4b6f2866111eca3122e49ea3c90c70f795ed62fa8a2dc862cf034df27a4aa"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.1/webplug-darwin-amd64.tar.gz"
      sha256 "342a5b88f2290dfb3df9d26233e60baae22954b705226ac3224f632b2dae807e"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.1/webplug-linux-arm64.tar.gz"
      sha256 "9cfbb7e2a05bd9ef191b02e9e588b9359bdc679b1f8d528489b788a188482e65"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.1/webplug-linux-amd64.tar.gz"
      sha256 "e008739cc5ec92eb611ea001b0fe8b8ddf724f7461cca2cc1c315d61807517ca"
    end
  end

  def install
    bin.install "webplug"
  end

  service do
    run [opt_bin/"webplug", "serve"]
    keep_alive true
    log_path var/"log/webplug.log"
    error_log_path var/"log/webplug.log"
  end

  def caveats
    <<~EOS
      Download Playwright WebKit once (~79 MB) before or after starting the service:
        webplug setup
        brew services start webplug

      Then open http://127.0.0.1:3030 to connect accounts.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/webplug version")
  end
end
