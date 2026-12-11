using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.FileProviders;

namespace ParentalControl.Service.Web;

/// <summary>The web files from wwwroot, embedded in the service assembly.</summary>
public static class WebAssets
{
    public static IFileProvider Provider { get; } = new ManifestEmbeddedFileProvider(typeof(WebAssets).Assembly, "wwwroot");

    public static IResult Html(string relativePath) => new HtmlResult(relativePath);

    private sealed class HtmlResult(string relativePath) : IResult
    {
        public async Task ExecuteAsync(HttpContext httpContext)
        {
            var file = Provider.GetFileInfo(relativePath);
            if (!file.Exists)
            {
                httpContext.Response.StatusCode = StatusCodes.Status404NotFound;
                return;
            }

            httpContext.Response.ContentType = "text/html; charset=utf-8";
            httpContext.Response.Headers.CacheControl = "no-cache";
            httpContext.Response.ContentLength = file.Length;
            await using var stream = file.CreateReadStream();
            await stream.CopyToAsync(httpContext.Response.Body, httpContext.RequestAborted);
        }
    }
}
