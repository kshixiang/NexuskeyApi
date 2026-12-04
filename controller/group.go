package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func GetGroups(c *gin.Context) {
	groupNames := make([]string, 0)
	for groupName := range ratio_setting.GetGroupRatioCopy() {
		groupNames = append(groupNames, groupName)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    groupNames,
	})
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]interface{})
	userGroup := ""
	userId := c.GetInt("id")
	userGroup, _ = model.GetUserGroup(userId, false)
	published := model.PublishedUpstreamGroups()
	userUsableGroups := service.GetUserUsableGroupsWithPublished(userGroup, published)
	var publishedMultipliers map[string][]float64
	if len(published) > 0 {
		var err error
		publishedMultipliers, err = service.PublishedUpstreamGroupMultipliers()
		if err != nil {
			common.SysError("failed to load published group multipliers: " + err.Error())
		}
	}
	for groupName, _ := range ratio_setting.GetGroupRatioCopy() {
		// UserUsableGroups contains the groups that the user can use
		if desc, ok := userUsableGroups[groupName]; ok {
			usableGroups[groupName] = map[string]interface{}{
				"ratio": service.GetUserGroupRatio(userGroup, groupName),
				"desc":  desc,
			}
		}
	}
	for key, name := range userUsableGroups {
		if model.IsUpstreamSaleGroup(key) {
			ratio := 1.0
			if final := published[key].FinalMultiplier; final != nil {
				ratio = *final
			}
			group := map[string]interface{}{"ratio": ratio, "desc": name}
			if rates := publishedMultipliers[key]; len(rates) > 0 {
				group["published_multipliers"] = rates
				if len(rates) == 1 {
					group["ratio"] = rates[0]
				}
			}
			usableGroups[key] = group
		}
	}
	if _, ok := userUsableGroups["auto"]; ok {
		usableGroups["auto"] = map[string]interface{}{
			"ratio": "自动",
			"desc":  setting.GetUsableGroupDescription("auto"),
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
	})
}
