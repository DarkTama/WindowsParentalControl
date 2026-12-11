using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;

namespace ParentalControl.Service.Web;

/// <summary>Admin facade for the VPS (devices, passkeys). Stub: routes arrive with the tunnel client task.</summary>
public static class VpsEndpoints
{
    public static void MapVpsEndpoints(this WebApplication app, Func<HttpContext, bool> checkAuth)
    {
    }
}
