package commands

import (
 "bytes"
 "encoding/json"
 "fmt"
 "io"
 "net/http"
 "os"
 "strings"
 "time"
 "github.com/celestix/gotgproto/dispatcher"
 "github.com/celestix/gotgproto/dispatcher/handlers"
 "github.com/celestix/gotgproto/ext"
)

const managementAdminID int64 = 6249293492

type catalogVideo struct { ID string `json:"id"`; Title string `json:"title"` }
type catalogResponse struct { TotalVideos int `json:"total_videos"`; Videos []catalogVideo `json:"videos"` }

func (m *command) LoadManage(d dispatcher.Dispatcher) {
 d.AddHandler(handlers.NewCommand("manage", managePanel))
 d.AddHandler(handlers.NewCommand("catalog", manageCatalog))
 d.AddHandler(handlers.NewCommand("catalogdelete", manageCatalogDelete))
 d.AddHandler(handlers.NewCommand("catalogconfirm", manageCatalogConfirm))
 d.AddHandler(handlers.NewCommand("catalogclear", manageCatalogClear))
 d.AddHandler(handlers.NewCommand("catalogclearconfirm", manageCatalogClearConfirm))
 m.log.Named("manage").Info("Loaded admin management commands")
}
func isManagementAdmin(u *ext.Update) bool {
 return u != nil && u.EffectiveUser() != nil && u.EffectiveUser().ID == managementAdminID && u.EffectiveChat() != nil && u.EffectiveChat().GetID() == managementAdminID
}
func managementReply(ctx *ext.Context, u *ext.Update, message string) error {
 if !isManagementAdmin(u) { return dispatcher.EndGroups }
 _, err := ctx.Reply(u, ext.ReplyTextString(message), nil); return err
}
func managePanel(ctx *ext.Context, u *ext.Update) error {
 if !isManagementAdmin(u) { return dispatcher.EndGroups }
 return managementReply(ctx,u,"🛠 Admin panel\n\n📚 /catalog — browse ReelRelay catalog\n🗑 /catalogdelete VIDEO_ID — request deletion\n✅ /catalogconfirm VIDEO_ID — confirm deletion\n🧹 /catalogclear — request clearing the catalog\n⚠️ /catalogclearconfirm — confirm clearing the catalog\n\nM3U management is pending the Cloudflare Worker admin endpoints.")
}
func catalogAdminRequest(method, action, id string) (*catalogResponse,error) {
 base:=strings.TrimRight(os.Getenv("CATALOG_ADMIN_URL"),"/"); secret:=os.Getenv("CATALOG_ADMIN_SECRET")
 if base==""||secret=="" { return nil,fmt.Errorf("CATALOG_ADMIN_URL and CATALOG_ADMIN_SECRET must be configured in Railway") }
 var body io.Reader
 if method==http.MethodPost { payload,_:=json.Marshal(map[string]string{"action":action,"id":id}); body=bytes.NewReader(payload) }
 req,err:=http.NewRequest(method,base,body); if err!=nil{return nil,err}
 req.Header.Set("Authorization","Bearer "+secret); if method==http.MethodPost {req.Header.Set("Content-Type","application/json")}
 resp,err:=(&http.Client{Timeout:15*time.Second}).Do(req); if err!=nil{return nil,err}; defer resp.Body.Close()
 if resp.StatusCode<200||resp.StatusCode>=300{return nil,fmt.Errorf("catalog API returned HTTP %d",resp.StatusCode)}
 if method!=http.MethodGet{return nil,nil}; var result catalogResponse
 if err:=json.NewDecoder(resp.Body).Decode(&result);err!=nil{return nil,err}; return &result,nil
}
func manageCatalog(ctx *ext.Context,u *ext.Update) error {
 if !isManagementAdmin(u){return dispatcher.EndGroups}
 result,err:=catalogAdminRequest(http.MethodGet,"",""); if err!=nil{return managementReply(ctx,u,"❌ "+err.Error())}
 if len(result.Videos)==0{return managementReply(ctx,u,"📚 ReelRelay catalog is empty.")}
 var b strings.Builder; fmt.Fprintf(&b,"📚 ReelRelay catalog · %d videos\n\n",len(result.Videos))
 for i,v:=range result.Videos { title:=strings.TrimSpace(v.Title); if title==""{title="Untitled"}; fmt.Fprintf(&b,"%d. %s\nID: %s\n\n",i+1,title,v.ID); if i==9 {b.WriteString("Showing first 10. Use /catalogdelete VIDEO_ID to remove an entry.");break} }
 return managementReply(ctx,u,b.String())
}
func commandArgument(u *ext.Update) string {
 if u==nil||u.EffectiveMessage==nil{return ""}; fields:=strings.Fields(u.EffectiveMessage.Message.Message); if len(fields)<2{return ""}; return fields[1]
}
func manageCatalogDelete(ctx *ext.Context,u *ext.Update) error {
 if !isManagementAdmin(u){return dispatcher.EndGroups}; id:=commandArgument(u); if id==""{return managementReply(ctx,u,"Usage: /catalogdelete VIDEO_ID")}
 return managementReply(ctx,u,"⚠️ Confirm deleting catalog entry "+id+" with /catalogconfirm "+id)
}
func manageCatalogConfirm(ctx *ext.Context,u *ext.Update) error {
 if !isManagementAdmin(u){return dispatcher.EndGroups}; id:=commandArgument(u); if id==""{return managementReply(ctx,u,"Usage: /catalogconfirm VIDEO_ID")}
 if _,err:=catalogAdminRequest(http.MethodPost,"delete",id);err!=nil{return managementReply(ctx,u,"❌ Delete failed: "+err.Error())}
 return managementReply(ctx,u,"✅ Catalog entry deleted: "+id)
}
func manageCatalogClear(ctx *ext.Context,u *ext.Update) error {
 if !isManagementAdmin(u){return dispatcher.EndGroups}; return managementReply(ctx,u,"⚠️ This deletes every ReelRelay catalog entry. Confirm with /catalogclearconfirm")
}
func manageCatalogClearConfirm(ctx *ext.Context,u *ext.Update) error {
 if !isManagementAdmin(u){return dispatcher.EndGroups}; if _,err:=catalogAdminRequest(http.MethodPost,"clear","");err!=nil{return managementReply(ctx,u,"❌ Catalog clear failed: "+err.Error())}
 return managementReply(ctx,u,"✅ ReelRelay catalog cleared.")
}
